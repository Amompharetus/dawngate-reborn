package dgserver

import (
	"database/sql"
	"path/filepath"
	"sync"
	"time"

	"dawngate/server/internal/blaze"
	"dawngate/server/internal/logging"
	_ "modernc.org/sqlite"
)

const chatLogRetention = 30 * 24 * time.Hour

type chatLogger struct {
	db   *sql.DB
	ch   chan blaze.ChatLogEntry // never closed: a connection may still send a line while the server stops
	quit chan struct{}
	done chan struct{}
	once sync.Once
	log  *logging.Log
}

func openChatLogger(dataDir string, log *logging.Log) (*chatLogger, error) {
	p := filepath.Join(dataDir, "chat_logs.db")
	db, err := sql.Open("sqlite", p+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS chat_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			channel_type TEXT NOT NULL,
			channel_key TEXT NOT NULL,
			match_id INTEGER NOT NULL DEFAULT 0,
			sender TEXT NOT NULL,
			message TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_chat_logs_ts ON chat_logs(ts DESC);
		CREATE INDEX IF NOT EXISTS idx_chat_logs_match ON chat_logs(match_id, ts DESC);
		CREATE INDEX IF NOT EXISTS idx_chat_logs_sender ON chat_logs(sender);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	cl := &chatLogger{
		db:   db,
		ch:   make(chan blaze.ChatLogEntry, 1024),
		quit: make(chan struct{}),
		done: make(chan struct{}),
		log:  log,
	}
	go cl.loop()
	return cl, nil
}

func (c *chatLogger) Enqueue(e blaze.ChatLogEntry) {
	select {
	case c.ch <- e:
	default:
	}
}

func (c *chatLogger) prune() {
	cutoff := time.Now().Add(-chatLogRetention).Unix()
	_, _ = c.db.Exec(`DELETE FROM chat_logs WHERE ts < ?`, cutoff)
}

func (c *chatLogger) insert(e blaze.ChatLogEntry) {
	_, err := c.db.Exec(
		`INSERT INTO chat_logs (ts, channel_type, channel_key, match_id, sender, message) VALUES (?, ?, ?, ?, ?, ?)`,
		e.Timestamp, e.ChannelType, e.ChannelKey, e.MatchID, e.Sender, e.Message,
	)
	if err != nil && c.log != nil {
		c.log.Logf("chatlog", "insert failed: %v", err)
	}
}

func (c *chatLogger) loop() {
	defer close(c.done)
	c.prune()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	for {
		select {
		case e := <-c.ch:
			c.insert(e)
		case <-ticker.C:
			c.prune()
		case <-c.quit:
			for { // the lines that were still waiting
				select {
				case e := <-c.ch:
					c.insert(e)
				default:
					return
				}
			}
		}
	}
}

// Close writes the waiting lines and closes the database. Lines sent later are dropped.
func (c *chatLogger) Close() {
	c.once.Do(func() {
		close(c.quit)
		<-c.done
		_ = c.db.Close()
	})
}

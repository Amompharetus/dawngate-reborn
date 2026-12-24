package dgserver

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"dawngate/server/internal/blaze"
)

// The chat log stays open while the server runs: lines sent after the start are kept, and a line that comes in while or
// after the server stops is dropped without a panic.
func TestChatLogStaysOpen(t *testing.T) {
	dir := t.TempDir()
	in, err := start(config{bind: "127.0.0.1", certs: testCerts(t), logDir: t.TempDir(), dataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	defer func() {
		if !stopped {
			in.stop()
		}
	}()
	if in.chatLog == nil {
		t.Fatal("no chat log with a data folder")
	}
	line := blaze.ChatLogEntry{Timestamp: time.Now().Unix(), ChannelType: "Party", ChannelKey: "Party 1", Sender: "A", Message: "hello"}
	for i := 0; i < 20; i++ {
		in.chatLog.Enqueue(line)
	}
	in.stop()
	stopped = true
	in.chatLog.Enqueue(line)
	in.chatLog.Close() // a second close does nothing

	db, err := sql.Open("sqlite", filepath.Join(dir, "chat_logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM chat_logs WHERE message = 'hello'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 20 {
		t.Errorf("%d lines kept, want 20", n)
	}
}

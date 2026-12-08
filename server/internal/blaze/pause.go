package blaze

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"dawngate/server/internal/gmshost"
	"dawngate/server/internal/store"
)

// Custom & Practice match pause/unpause controller.
//
// Commands (case-insensitive, single token; /p is deliberately NOT accepted):
//   - Pause:   /pause, /stop, /s
//   - Unpause: /unpause, /resume
//
// Rules:
//   - Only active in Custom (ModeCustom, including Group Practice) and Solo Practice (ModePractice) matches
//     while the match is in progress (GameStateInGame). Matchmade PvP (ModePvP) is always rejected.
//   - Any active team player may pause or unpause. Spectators (SpectatorTeam / GMS index >= 10) are strictly
//     excluded even in Practice matches.
//   - Unpausing runs a non-cancellable 5-second countdown broadcasting each second in All Chat (System chat
//     line to every participant in the match, including spectators) naming the player who paused/unpaused.
//     Typing /pause, /stop, or /s during the 5-second countdown does NOT cancel the unpause.
//   - Cumulative pause budget per match is 30 minutes (MaxMatchPauseDuration) across all pauses combined.
//     Once exhausted while paused, the match automatically unpauses (with the 5-second countdown) and cannot
//     be paused again for the rest of that match.

const (
	// MaxMatchPauseDuration is the total cumulative pause budget across all pauses in a single match.
	MaxMatchPauseDuration = 30 * time.Minute
	// UnpauseCountdownSeconds is the length of the non-cancellable resume countdown.
	UnpauseCountdownSeconds = 5

	// Broadcast record IDs (sysmsg.go's GameUI +0x94B0 keeps up to 64 records; 1-16 operator, 100 online count,
	// 101 map note, 102..111 rules/map balance). Updating a fixed ID in place never evicts other broadcasts.
	PauseBroadcastID = 120 // match-wide pause/resume announcements (players + spectators)
	PauseNoticeID    = 121 // private error/status notices to the command sender only

	pauseNoteSeconds = 10
)

type pauseAction int

const (
	pauseActionNone pauseAction = iota
	pauseActionPause
	pauseActionUnpause
)

// pauseState holds per-match pause accounting (guarded by hostedGame.mu).
type pauseState struct {
	paused    bool
	resuming  bool
	exhausted bool
	used      time.Duration
	pausedAt  time.Time
	gen       uint64
	capTimer  *time.Timer
	stopCh    chan struct{}
	stopped   bool
}

// parsePauseCommand parses a single-token chat command into a pause or unpause action.
// Exact commands: /pause, /stop, /s (pause) and /unpause, /resume (unpause). /p is NOT accepted.
func parsePauseCommand(text string) (pauseAction, bool) {
	fields := strings.Fields(text)
	if len(fields) != 1 {
		return pauseActionNone, false
	}
	switch strings.ToLower(fields[0]) {
	case "/pause", "/stop", "/s":
		return pauseActionPause, true
	case "/unpause", "/resume":
		return pauseActionUnpause, true
	default:
		return pauseActionNone, false
	}
}

func (s *Server) pauseCapDuration() time.Duration {
	if s.PauseCap > 0 {
		return s.PauseCap
	}
	return MaxMatchPauseDuration
}

func (s *Server) pauseTickDuration() time.Duration {
	if s.PauseTick > 0 {
		return s.PauseTick
	}
	return time.Second
}

// tryMatchPauseCommand intercepts /pause, /stop, /s, /unpause, /resume sent to a match's chat channel
// before relay() runs so the raw command text never leaks into chat.
func (s *Server) tryMatchPauseCommand(r *Request, sender store.Persona, msg ClientMessage) (handled bool, errCode uint16, why string) {
	if msg.Type != MessageTypeChat || len(msg.Targets) != 1 {
		return false, 0, ""
	}
	if msg.TargetType != ObjTypePlaygroup && msg.TargetType != ObjTypeGame {
		return false, 0, ""
	}
	text, ok := msg.Attr(MsgAttrText)
	if !ok || strings.TrimSpace(text) == "" {
		text, _ = msg.Attr(MsgAttrTextUnfiltered)
	}
	action, isPause := parsePauseCommand(text)
	if !isPause {
		return false, 0, ""
	}

	targetID := msg.Targets[0]
	var gameID int64
	switch msg.TargetType {
	case ObjTypeGame:
		gameID = targetID
		members, ok := s.groups.memberIDs(0, fmt.Sprintf("GG-%d", gameID))
		if ok {
			if !slices.Contains(members, sender.ID) {
				return true, ErrMessagingTargetNotFound, fmt.Sprintf("game %d: not a member", gameID)
			}
		} else if _, in := s.matchTeamOf(gameID, sender.ID); !in {
			return true, ErrMessagingTargetNotFound, fmt.Sprintf("game %d: not a member", gameID)
		}
	case ObjTypePlaygroup:
		key, members, ok := s.groups.keyAndMemberIDs(targetID)
		if !ok {
			return false, 0, ""
		}
		mc, isMatch := parseMatchChatKey(key)
		if !isMatch {
			// Party or other non-match playgroup: do not intercept.
			return false, 0, ""
		}
		if !slices.Contains(members, sender.ID) {
			return true, ErrMessagingTargetNotFound, fmt.Sprintf("playgroup %d: not a member", targetID)
		}
		gameID = mc.game
	}

	// Apply the standard messaging rate bucket so pause commands cannot spam system broadcasts.
	m := &s.msgs
	now := s.Now()
	m.mu.Lock()
	m.initLocked()
	allowed := m.allowLocked(sender.ID, now)
	m.mu.Unlock()
	if !allowed {
		return true, ErrMessagingUnknown, "rate limit"
	}

	r.After(func() {
		s.handleMatchPause(gameID, sender, r.Conn, action)
	})
	return true, 0, ""
}

// keyAndMemberIDs returns a playgroup's unique key and member BlazeIds by PGID.
func (p *playgroups) keyAndMemberIDs(id int64) (string, []int64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pg := p.byID[id]
	if pg == nil {
		return "", nil, false
	}
	ids := make([]int64, len(pg.members))
	for i, m := range pg.members {
		ids[i] = m.BlazeID
	}
	return pg.info.Key, ids, true
}

func (s *Server) handleMatchPause(gameID int64, sender store.Persona, conn *Conn, action pauseAction) {
	hg := s.hosted.get(gameID)
	if hg == nil {
		s.sendPauseSystemLine(conn, PauseNoticeID, "Pause is only available in Custom and Practice matches.")
		return
	}
	hg.handlePause(sender, conn, action)
}

func (hg *hostedGame) handlePause(sender store.Persona, conn *Conn, action pauseAction) {
	s := hg.s
	capDur := s.pauseCapDuration()

	hg.mu.Lock()
	if hg.ended {
		hg.mu.Unlock()
		return
	}
	hp := hg.playerLocked(sender.ID)
	if hp == nil || hp.removed {
		hg.mu.Unlock()
		return
	}
	// Spectators are strictly excluded from pausing or unpausing in ALL modes (Custom AND Practice).
	if hp.p.Team == SpectatorTeam || (hp.indexed && hp.index >= 10) {
		hg.mu.Unlock()
		s.Log.Logf("blaze", "   game %d: spectator %d %q refused pause/unpause command", hg.game.ID, sender.ID, sender.Name)
		s.sendPauseSystemLine(conn, PauseNoticeID, "Spectators cannot pause or unpause the game.")
		return
	}
	// Pause is ONLY allowed in Custom and Practice matches (never in matchmade PvP).
	if hg.mode != gmshost.ModeCustom && hg.mode != gmshost.ModePractice {
		hg.mu.Unlock()
		s.Log.Logf("blaze", "   game %d (%s): %d %q refused pause/unpause (mode not allowed)", hg.game.ID, hg.mode, sender.ID, sender.Name)
		s.sendPauseSystemLine(conn, PauseNoticeID, "Pause is only available in Custom and Practice matches.")
		return
	}
	if hg.state != GameStateInGame || hg.match == nil {
		hg.mu.Unlock()
		s.sendPauseSystemLine(conn, PauseNoticeID, "You can only pause while the match is in progress.")
		return
	}

	ps := &hg.pause
	switch action {
	case pauseActionPause:
		// Typing /pause during the 5-second unpause countdown MUST NOT cancel the unpause.
		if ps.resuming {
			hg.mu.Unlock()
			s.sendPauseSystemLine(conn, PauseNoticeID, "The game is already resuming.")
			return
		}
		if ps.paused {
			hg.mu.Unlock()
			s.sendPauseSystemLine(conn, PauseNoticeID, "The game is already paused.")
			return
		}
		rem := capDur - ps.used
		if ps.exhausted || rem <= 0 {
			ps.exhausted = true
			hg.mu.Unlock()
			s.sendPauseSystemLine(conn, PauseNoticeID, "Maximum pause time (30 minutes) has been exhausted for this match.")
			return
		}

		ps.paused = true
		ps.pausedAt = s.Now()
		ps.gen++
		gen := ps.gen
		usedBefore := ps.used
		if ps.capTimer != nil {
			ps.capTimer.Stop()
		}
		ps.capTimer = time.AfterFunc(rem, func() { hg.onPauseCapReached(gen) })
		mt := hg.match
		conns := hg.activeConnsLocked()
		hg.mu.Unlock()

		s.Log.Logf("blaze", "   game %d: paused by %d %q (remaining pause budget %s)", hg.game.ID, sender.ID, sender.Name, rem.Round(time.Second))
		mt.SetPause(true)
		line := fmt.Sprintf("%s paused the game.", sender.Name)
		if usedBefore > 0 {
			line = fmt.Sprintf("%s paused the game. (%s remaining)", sender.Name, formatPauseRemaining(rem))
		}
		s.broadcastPauseSystemLine(conns, PauseBroadcastID, line)

	case pauseActionUnpause:
		if !ps.paused {
			hg.mu.Unlock()
			s.sendPauseSystemLine(conn, PauseNoticeID, "The game is not paused.")
			return
		}
		if ps.resuming {
			hg.mu.Unlock()
			s.sendPauseSystemLine(conn, PauseNoticeID, "The game is already resuming.")
			return
		}
		ps.resuming = true
		if ps.capTimer != nil {
			ps.capTimer.Stop()
			ps.capTimer = nil
		}
		stopCh := ps.ensureStopChLocked()
		gen := ps.gen
		hg.mu.Unlock()

		s.Log.Logf("blaze", "   game %d: unpause countdown started by %d %q", hg.game.ID, sender.ID, sender.Name)
		go hg.runUnpauseCountdown(gen, sender.Name, false, stopCh)
	}
}

func (hg *hostedGame) onPauseCapReached(gen uint64) {
	s := hg.s
	capDur := s.pauseCapDuration()

	hg.mu.Lock()
	ps := &hg.pause
	if hg.ended || !ps.paused || ps.resuming || ps.gen != gen {
		hg.mu.Unlock()
		return
	}
	ps.exhausted = true
	ps.used = capDur
	ps.resuming = true
	if ps.capTimer != nil {
		ps.capTimer.Stop()
		ps.capTimer = nil
	}
	stopCh := ps.ensureStopChLocked()
	hg.mu.Unlock()

	s.Log.Logf("blaze", "   game %d: 30-minute pause cap reached; auto-resuming", hg.game.ID)
	hg.runUnpauseCountdown(gen, "", true, stopCh)
}

func (hg *hostedGame) runUnpauseCountdown(gen uint64, who string, capHit bool, stopCh <-chan struct{}) {
	s := hg.s
	tick := s.pauseTickDuration()

	broadcast := func(text string) {
		hg.mu.Lock()
		if hg.ended {
			hg.mu.Unlock()
			return
		}
		conns := hg.activeConnsLocked()
		hg.mu.Unlock()
		s.broadcastPauseSystemLine(conns, PauseBroadcastID, text)
	}

	if capHit {
		broadcast(fmt.Sprintf("Maximum pause time (30 minutes) reached. Resuming the game in %d...", UnpauseCountdownSeconds))
	} else {
		broadcast(fmt.Sprintf("%s is resuming the game in %d...", who, UnpauseCountdownSeconds))
	}

	timer := time.NewTimer(tick)
	defer timer.Stop()

	for sec := UnpauseCountdownSeconds - 1; sec >= 1; sec-- {
		select {
		case <-stopCh:
			return
		case <-timer.C:
		}
		if capHit {
			broadcast(fmt.Sprintf("Resuming the game in %d...", sec))
		} else {
			broadcast(fmt.Sprintf("%s is resuming the game in %d...", who, sec))
		}
		timer.Reset(tick)
	}

	select {
	case <-stopCh:
		return
	case <-timer.C:
	}

	capDur := s.pauseCapDuration()
	hg.mu.Lock()
	ps := &hg.pause
	if hg.ended || !ps.paused || ps.gen != gen {
		hg.mu.Unlock()
		return
	}
	if !ps.pausedAt.IsZero() {
		if dt := s.Now().Sub(ps.pausedAt); dt > 0 {
			ps.used += dt
		}
	}
	if capHit || ps.used >= capDur {
		ps.used = capDur
		ps.exhausted = true
	}
	ps.paused = false
	ps.resuming = false
	ps.pausedAt = time.Time{}
	mt := hg.match
	conns := hg.activeConnsLocked()
	hg.mu.Unlock()

	if mt != nil {
		mt.SetPause(false)
	}
	s.Log.Logf("blaze", "   game %d: resumed (total pause time used %s)", hg.game.ID, hg.pauseUsed().Round(time.Second))
	s.broadcastPauseSystemLine(conns, PauseBroadcastID, "Game resumed.")
}

func (hg *hostedGame) pauseUsed() time.Duration {
	hg.mu.Lock()
	defer hg.mu.Unlock()
	return hg.pause.used
}

func (hg *hostedGame) stopPause() {
	hg.mu.Lock()
	ps := &hg.pause
	if ps.capTimer != nil {
		ps.capTimer.Stop()
		ps.capTimer = nil
	}
	if !ps.stopped {
		ps.stopped = true
		if ps.stopCh != nil {
			close(ps.stopCh)
		}
	}
	ps.paused = false
	ps.resuming = false
	hg.mu.Unlock()
}

func (ps *pauseState) ensureStopChLocked() chan struct{} {
	if ps.stopCh == nil {
		ps.stopCh = make(chan struct{})
		if ps.stopped {
			close(ps.stopCh)
		}
	}
	return ps.stopCh
}

func (hg *hostedGame) activeConnsLocked() []*Conn {
	var out []*Conn
	for _, hp := range hg.players {
		if !hp.removed && hp.conn != nil && !slices.Contains(out, hp.conn) {
			out = append(out, hp.conn)
		}
	}
	return out
}

func formatPauseRemaining(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int((d + time.Second - 1) / time.Second)
	m, s := secs/60, secs%60
	if m > 0 {
		return fmt.Sprintf("%dm %02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// PauseSystemMessage builds a System broadcast chat line (TAG 2, BroadcastChatLine) shown in-game via
// GameChatWindow::OnGameSystemMessage (never filtered by block lists, wakes faded chat, visible to both teams & spectators).
func PauseSystemMessage(id int64, text string) ClientMessage {
	return SystemMessage(SystemTagBroadcast, []MsgAttr{
		{BroadcastAttrID, fmt.Sprint(id)},
		{BroadcastAttrFlags, fmt.Sprint(BroadcastChatLine)},
		{BroadcastAttrSeconds, fmt.Sprint(pauseNoteSeconds)},
		{BroadcastAttrText, text},
	})
}

func (s *Server) sendPauseSystemLine(c *Conn, id int64, text string) {
	if c == nil {
		return
	}
	s.broadcastPauseSystemLine([]*Conn{c}, id, text)
}

func (s *Server) broadcastPauseSystemLine(conns []*Conn, id int64, text string) {
	if len(conns) == 0 {
		return
	}
	var register []*Conn
	sm := &s.sys
	sm.mu.Lock()
	if sm.pauseNotes == nil {
		sm.pauseNotes = map[*Conn]map[int64]string{}
	}
	for _, c := range conns {
		if c == nil {
			continue
		}
		per := sm.pauseNotes[c]
		if per == nil {
			per = map[int64]string{}
			sm.pauseNotes[c] = per
			register = append(register, c)
		}
		// GameUI_AddBroadcastMessage only re-displays a record when its text differs from the previous value
		// stored under that ID; toggling a single trailing space guarantees consecutive identical messages still show.
		line := text
		if per[id] == line {
			if strings.HasSuffix(line, " ") {
				line = strings.TrimSuffix(line, " ")
			} else {
				line += " "
			}
		}
		per[id] = line
		s.pushSystemLocked(c, []ClientMessage{PauseSystemMessage(id, line)})
	}
	sm.mu.Unlock()
	for _, c := range register {
		conn := c
		conn.OnSessionEnd(func() {
			sm.mu.Lock()
			delete(sm.pauseNotes, conn)
			sm.mu.Unlock()
		})
	}
}

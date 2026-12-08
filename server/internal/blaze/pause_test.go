package blaze

import (
	"strings"
	"testing"
	"time"

	"dawngate/server/internal/gmshost"
	"dawngate/server/internal/tdf"
)

func TestParsePauseCommand(t *testing.T) {
	cases := []struct {
		in   string
		want pauseAction
		ok   bool
	}{
		{"/pause", pauseActionPause, true},
		{"/PAUSE", pauseActionPause, true},
		{"  /stop  ", pauseActionPause, true},
		{"/Stop", pauseActionPause, true},
		{"/s", pauseActionPause, true},
		{"/S", pauseActionPause, true},
		{"/unpause", pauseActionUnpause, true},
		{"/UNPAUSE", pauseActionUnpause, true},
		{"/resume", pauseActionUnpause, true},
		{"  /Resume ", pauseActionUnpause, true},
		// Explicitly excluded / non-commands:
		{"/p", pauseActionNone, false},
		{"/P", pauseActionNone, false},
		{"/s BadPlayer", pauseActionNone, false},
		{"/pause extra", pauseActionNone, false},
		{"/unpause now", pauseActionNone, false},
		{"pause", pauseActionNone, false},
		{"", pauseActionNone, false},
	}
	for _, c := range cases {
		got, ok := parsePauseCommand(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("parsePauseCommand(%q) = (%v, %v), want (%v, %v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

// sysBroadcastText decodes a Messaging::NotifyMessage carrying a SystemTagBroadcast and returns (id, text, ok).
func sysBroadcastText(t *testing.T, body []byte) (int64, string, bool) {
	t.Helper()
	st, err := tdf.Decode(body)
	if err != nil {
		t.Fatalf("decode NotifyMessage: %v", err)
	}
	pyld, ok := st.Sub("PYLD")
	if !ok {
		return 0, "", false
	}
	cm, ok := ClientMessageFromRequest(pyld)
	if !ok || cm.Type != MessageTypeSystem || cm.Tag != SystemTagBroadcast {
		return 0, "", false
	}
	idStr, _ := cm.Attr(BroadcastAttrID)
	txt, _ := cm.Attr(BroadcastAttrText)
	var id int64
	for _, ch := range idStr {
		if ch >= '0' && ch <= '9' {
			id = id*10 + int64(ch-'0')
		}
	}
	return id, txt, true
}

// expectSysLine waits for the next NotifyMessage on client c and checks that it is a System broadcast matching wantID and substr.
func expectSysLine(t *testing.T, c *tcpClient, wantID int64, substr string) string {
	t.Helper()
	f := c.note(ComponentMessaging, NotifyMessageID)
	id, txt, ok := sysBroadcastText(t, f.Payload)
	if !ok {
		t.Fatalf("%s: expected system broadcast, got non-system NotifyMessage", c.name)
	}
	if id != wantID {
		t.Fatalf("%s: broadcast id %d, want %d (text=%q)", c.name, id, wantID, txt)
	}
	if !strings.Contains(txt, substr) {
		t.Fatalf("%s: broadcast text %q does not contain %q", c.name, txt, substr)
	}
	return txt
}

// setupPauseMatch wires a hostedGame with a real gmshost.Manager + fake host receiving SetPause lines.
func setupPauseMatch(t *testing.T, ts *tcpServer, mode string, players []*hostedPlayer) (*hostedGame, int64, chan gmshost.SetPause) {
	t.Helper()
	setPauses := make(chan gmshost.SetPause, 32)
	hostReady := make(chan struct{})
	launcher := &gmshost.FakeLauncher{
		Run: func(env gmshost.Env, p *gmshost.FakeProcess) {
			gmshost.PlayHost(env, p, func(h *gmshost.HostConn, cg gmshost.CreateGame) error {
				if err := h.Send(gmshost.GameReady{Port: GMSPort}); err != nil {
					return err
				}
				close(hostReady)
				for {
					m, err := h.Recv(5 * time.Second)
					if err != nil {
						return nil
					}
					switch v := m.(type) {
					case gmshost.SetPause:
						setPauses <- v
					case gmshost.AbortGame:
						p.Exit(0)
						return nil
					}
				}
			})
		},
	}
	mgr := gmshost.NewManager(gmshost.Config{
		Log:              ts.s.Log,
		Launcher:         launcher,
		Pool:             gmshost.NewPool(GMSPort, GMSPort),
		HeartbeatTimeout: 10 * time.Second,
		ExitTimeout:      time.Second,
	})
	if err := mgr.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	ts.s.Hosts = mgr

	gid := ts.s.gameIDs.Add(1)
	g := Game{ID: gid, Name: "Pause Test"}
	hg := &hostedGame{
		s:       ts.s,
		game:    g,
		mode:    mode,
		started: ts.s.Now(),
		replied: make(chan struct{}),
		state:   GameStateInGame,
		players: players,
	}
	close(hg.replied)
	ts.s.hosted.add(hg)

	spec := gmshost.CreateGame{GameID: gid, Level: HostedLevel, Mode: mode}
	mt, err := mgr.Start(spec, gmshost.Events{})
	if err != nil {
		t.Fatal(err)
	}
	hg.mu.Lock()
	hg.match = mt
	hg.mu.Unlock()
	<-hostReady

	// Join every player into GG-<gid> chat playgroup.
	key := "GG-" + string(rune('0'+gid))
	if gid >= 10 {
		t.Fatalf("gid %d", gid)
	}
	var ggID int64
	for _, hp := range players {
		res := ts.s.groups.createOrJoin(matchChatInfo(key), true, PlaygroupMember{BlazeID: hp.p.ID, Name: hp.p.Name}, hp.conn)
		if res.err != 0 {
			t.Fatalf("createOrJoin %s: err %#x", key, res.err)
		}
		ggID = res.info.ID
	}
	return hg, ggID, setPauses
}

func clientConnOf(t *testing.T, s *Server, id int64) *Conn {
	t.Helper()
	s.msgs.mu.Lock()
	defer s.msgs.mu.Unlock()
	cs := s.msgs.online[id]
	if len(cs) == 0 {
		t.Fatalf("no online conn for persona %d", id)
	}
	return cs[0]
}

func TestPauseCustomSpectatorAndNonCancellableCountdown(t *testing.T) {
	ts := newTCPServer(t, func(s *Server) {
		s.PauseTick = 20 * time.Millisecond
		s.PauseCap = 30 * time.Minute
	})
	a := ts.client("alice@example.com")
	b := ts.client("bob@example.com")
	sp := ts.client("spec@example.com")

	players := []*hostedPlayer{
		{p: Player{ID: a.id, Name: a.name, Team: 0}, conn: clientConnOf(t, ts.s, a.id), index: 0, indexed: true},
		{p: Player{ID: b.id, Name: b.name, Team: 1}, conn: clientConnOf(t, ts.s, b.id), index: 5, indexed: true},
		{p: Player{ID: sp.id, Name: sp.name, Team: SpectatorTeam}, conn: clientConnOf(t, ts.s, sp.id), index: 10, indexed: true},
	}
	hg, ggID, setPauses := setupPauseMatch(t, ts, gmshost.ModeCustom, players)
	defer hg.stopPause()

	// 1. Spectator cannot pause with any alias.
	for _, cmd := range []string{"/pause", "/stop", "/s"} {
		wantOK(t, "spectator "+cmd, sp.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine(cmd), ggID)))
		expectSysLine(t, sp, PauseNoticeID, "Spectators cannot pause or unpause")
	}
	select {
	case p := <-setPauses:
		t.Fatalf("spectator triggered SetPause: %+v", p)
	case <-time.After(30 * time.Millisecond):
	}
	a.none(ComponentMessaging, NotifyMessageID, 30*time.Millisecond)

	// 2. /p is NOT an alias — relayed as ordinary chat!
	wantOK(t, "A /p", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/p"), ggID)))
	a.msgNote(a)
	b.msgNote(a)
	sp.msgNote(a)

	// 3. Player A pauses with /pause -> host gets SetPause(true), everyone (incl. spectator) gets All-Chat broadcast naming A.
	wantOK(t, "A /pause", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/pause"), ggID)))
	select {
	case p := <-setPauses:
		if !p.Paused {
			t.Fatalf("want Paused=true, got false")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SetPause(true)")
	}
	for _, c := range []*tcpClient{a, b, sp} {
		expectSysLine(t, c, PauseBroadcastID, a.name+" paused the game.")
	}

	// 4. Spectator still cannot unpause while paused.
	wantOK(t, "spectator /unpause", sp.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/unpause"), ggID)))
	expectSysLine(t, sp, PauseNoticeID, "Spectators cannot pause or unpause")

	// 5. Player B starts unpause with /resume; during the 5-tick countdown Player A sends /pause, /stop, /s -> MUST NOT cancel!
	wantOK(t, "B /resume", b.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/resume"), ggID)))
	// Expect tick 5 on all three clients first.
	for _, c := range []*tcpClient{a, b, sp} {
		expectSysLine(t, c, PauseBroadcastID, b.name+" is resuming the game in 5...")
	}
	// Try to cancel with /pause during countdown.
	wantOK(t, "A /pause during countdown", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/pause"), ggID)))
	// Drain remaining countdown messages 4..1 and "Game resumed." on B & SP, and verify A also gets all countdown ticks + notice.
	for _, want := range []string{
		b.name + " is resuming the game in 4...",
		b.name + " is resuming the game in 3...",
		b.name + " is resuming the game in 2...",
		b.name + " is resuming the game in 1...",
		"Game resumed.",
	} {
		expectSysLine(t, b, PauseBroadcastID, want)
		expectSysLine(t, sp, PauseBroadcastID, want)
	}
	// On A, both the private PauseNoticeID ("already resuming") and the 5 PauseBroadcastID lines arrive.
	sawNotice := false
	var aBroadcasts []string
	for len(aBroadcasts) < 5 || !sawNotice {
		f := a.note(ComponentMessaging, NotifyMessageID)
		id, txt, ok := sysBroadcastText(t, f.Payload)
		if !ok {
			t.Fatalf("unexpected non-system msg on A")
		}
		if id == PauseNoticeID && strings.Contains(txt, "already resuming") {
			sawNotice = true
		} else if id == PauseBroadcastID {
			aBroadcasts = append(aBroadcasts, txt)
		}
	}
	if len(aBroadcasts) != 5 || !strings.Contains(aBroadcasts[4], "Game resumed.") {
		t.Fatalf("A broadcasts: %v", aBroadcasts)
	}
	select {
	case p := <-setPauses:
		if p.Paused {
			t.Fatalf("want Paused=false after countdown, got true")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SetPause(false)")
	}

	// 6. Verify /s and /unpause aliases work too (and /s shows remaining time since some time was used).
	wantOK(t, "B /s", b.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/s"), ggID)))
	select {
	case p := <-setPauses:
		if !p.Paused {
			t.Fatalf("want Paused=true from /s")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SetPause(true) from /s")
	}
	expectSysLine(t, a, PauseBroadcastID, b.name+" paused the game.")
	expectSysLine(t, b, PauseBroadcastID, b.name+" paused the game.")
	expectSysLine(t, sp, PauseBroadcastID, b.name+" paused the game.")

	wantOK(t, "A /unpause", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/unpause"), ggID)))
	for _, want := range []string{
		a.name + " is resuming the game in 5...",
		a.name + " is resuming the game in 4...",
		a.name + " is resuming the game in 3...",
		a.name + " is resuming the game in 2...",
		a.name + " is resuming the game in 1...",
		"Game resumed.",
	} {
		for _, c := range []*tcpClient{a, b, sp} {
			expectSysLine(t, c, PauseBroadcastID, want)
		}
	}
	select {
	case p := <-setPauses:
		if p.Paused {
			t.Fatalf("want Paused=false from /unpause")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SetPause(false)")
	}
}

func TestPausePracticeAllowedButSpectatorBlocked(t *testing.T) {
	ts := newTCPServer(t, func(s *Server) {
		s.PauseTick = 10 * time.Millisecond
	})
	p1 := ts.client("solo@example.com")
	sp := ts.client("specprac@example.com")

	players := []*hostedPlayer{
		{p: Player{ID: p1.id, Name: p1.name, Team: 0}, conn: clientConnOf(t, ts.s, p1.id), index: 0, indexed: true},
		{p: Player{ID: sp.id, Name: sp.name, Team: SpectatorTeam}, conn: clientConnOf(t, ts.s, sp.id), index: 10, indexed: true},
	}
	hg, ggID, setPauses := setupPauseMatch(t, ts, gmshost.ModePractice, players)
	defer hg.stopPause()

	// Spectator in Practice is STILL strictly blocked!
	wantOK(t, "spec in practice /pause", sp.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/pause"), ggID)))
	expectSysLine(t, sp, PauseNoticeID, "Spectators cannot pause or unpause")
	select {
	case p := <-setPauses:
		t.Fatalf("spectator paused practice match: %+v", p)
	case <-time.After(30 * time.Millisecond):
	}

	// Practice player pauses with /stop and unpauses with /unpause.
	wantOK(t, "p1 /stop", p1.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/stop"), ggID)))
	if p := <-setPauses; !p.Paused {
		t.Fatalf("want Paused=true")
	}
	expectSysLine(t, p1, PauseBroadcastID, p1.name+" paused the game.")
	expectSysLine(t, sp, PauseBroadcastID, p1.name+" paused the game.")

	wantOK(t, "p1 /unpause", p1.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/unpause"), ggID)))
	for _, want := range []string{"5...", "4...", "3...", "2...", "1...", "Game resumed."} {
		expectSysLine(t, p1, PauseBroadcastID, want)
		expectSysLine(t, sp, PauseBroadcastID, want)
	}
	if p := <-setPauses; p.Paused {
		t.Fatalf("want Paused=false")
	}
}

func TestPausePvPRejected(t *testing.T) {
	ts := newTCPServer(t, nil)
	p1 := ts.client("pvp@example.com")

	players := []*hostedPlayer{
		{p: Player{ID: p1.id, Name: p1.name, Team: 0}, conn: clientConnOf(t, ts.s, p1.id), index: 0, indexed: true},
	}
	hg, ggID, setPauses := setupPauseMatch(t, ts, gmshost.ModePvP, players)
	defer hg.stopPause()

	for _, cmd := range []string{"/pause", "/stop", "/s", "/unpause", "/resume"} {
		wantOK(t, "pvp "+cmd, p1.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine(cmd), ggID)))
		expectSysLine(t, p1, PauseNoticeID, "only available in Custom and Practice")
	}
	select {
	case p := <-setPauses:
		t.Fatalf("PvP triggered SetPause: %+v", p)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestPauseCumulativeCapAutoUnpausesAndBlocksFurtherPauses(t *testing.T) {
	ts := newTCPServer(t, func(s *Server) {
		s.PauseCap = 120 * time.Millisecond
		s.PauseTick = 10 * time.Millisecond
	})
	a := ts.client("cap@example.com")

	players := []*hostedPlayer{
		{p: Player{ID: a.id, Name: a.name, Team: 0}, conn: clientConnOf(t, ts.s, a.id), index: 0, indexed: true},
	}
	hg, ggID, setPauses := setupPauseMatch(t, ts, gmshost.ModeCustom, players)
	defer hg.stopPause()

	// Pause 1: wait ~40ms then manually unpause (~90ms total consumed including 50ms countdown).
	wantOK(t, "pause 1", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/pause"), ggID)))
	if p := <-setPauses; !p.Paused {
		t.Fatalf("pause 1: want Paused=true")
	}
	expectSysLine(t, a, PauseBroadcastID, a.name+" paused the game.")
	time.Sleep(40 * time.Millisecond)

	wantOK(t, "unpause 1", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/unpause"), ggID)))
	for _, want := range []string{"5...", "4...", "3...", "2...", "1...", "Game resumed."} {
		expectSysLine(t, a, PauseBroadcastID, want)
	}
	if p := <-setPauses; p.Paused {
		t.Fatalf("unpause 1: want Paused=false")
	}

	// Pause 2: remaining budget (~30ms) runs out automatically -> auto-unpauses!
	wantOK(t, "pause 2", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/pause"), ggID)))
	if p := <-setPauses; !p.Paused {
		t.Fatalf("pause 2: want Paused=true")
	}
	expectSysLine(t, a, PauseBroadcastID, a.name+" paused the game.")

	// Expect automatic cap-exhaustion countdown without any /unpause command!
	for _, want := range []string{
		"Maximum pause time (30 minutes) reached. Resuming the game in 5...",
		"Resuming the game in 4...",
		"Resuming the game in 3...",
		"Resuming the game in 2...",
		"Resuming the game in 1...",
		"Game resumed.",
	} {
		expectSysLine(t, a, PauseBroadcastID, want)
	}
	select {
	case p := <-setPauses:
		if p.Paused {
			t.Fatalf("auto-unpause: want Paused=false")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for auto-unpause SetPause(false)")
	}

	// Pause 3: cap exhausted -> cannot pause again for the rest of the match!
	wantOK(t, "pause 3 exhausted", a.sendMsg(msg(MessageTypeChat, MessageFlagEcho, ObjTypePlaygroup, chatLine("/pause"), ggID)))
	expectSysLine(t, a, PauseNoticeID, "Maximum pause time (30 minutes) has been exhausted")
	select {
	case p := <-setPauses:
		t.Fatalf("exhausted match allowed pause: %+v", p)
	case <-time.After(40 * time.Millisecond):
	}
}

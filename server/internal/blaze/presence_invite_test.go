package blaze

import (
	"testing"

	"dawngate/server/internal/store"
	"dawngate/server/internal/tdf"
)

func presenceVal(t *testing.T, st *tdf.Struct) int64 {
	t.Helper()
	data, ok := st.Sub("DATA")
	if !ok {
		t.Fatalf("missing DATA in %+v", st)
	}
	f, ok := data.Get("CMAP")
	if !ok {
		t.Fatalf("missing CMAP in DATA")
	}
	for _, e := range f.Value.(*tdf.Map).Entries {
		if e.Key == int64(PresenceAttribute) {
			return e.Value.(int64)
		}
	}
	t.Fatalf("CMAP lacks PresenceAttribute %#x", PresenceAttribute)
	return 0
}

func updatePresencePayload(v int64) []byte {
	return tdf.NewWriter().Int("ATID", PresenceAttribute).Int("OPER", 0).Int("UREA", 0).Int("VALU", v).Bytes()
}

// Verifies that presence transitions reach all observers (friends, chatroom peers, and any other online
// client that knows the user via RecentPlayers/UserAdded) in the exact order PresenceMgr (0x00AA9C40)
// requires: UserUpdated(FLGS=3) before UserSessionExtendedDataUpdate(CMAP) when online, and
// UserSessionExtendedDataUpdate(0) before UserUpdated(FLGS=1) when offline.
func TestPresenceBroadcastAllObserversAndMatchEnd(t *testing.T) {
	ts := newTCPServer(t, nil)

	// Pre-create accounts so alice has bob in RecentPlayers (NOT Friends!).
	alice := ts.client("alice@example.com")
	bob := ts.client("bob@example.com")
	bobID := bob.id
	aliceID := alice.id

	// Bob logs out before Alice refreshes lists.
	bob.c.Close()

	// Add bob to alice's recent players list in the store.
	if _, err := ts.s.Store.Update(store.FirstUserID, func(a *store.Account) {
		a.Lists.Recent = []store.ListMember{{ID: bobID, Name: "bob"}}
	}); err != nil {
		t.Fatal(err)
	}

	// Alice logs in fresh while Bob is offline: getLists introduces Bob as offline (FLGS=1, CMAP=0).
	alice.c.Close()
	alice = ts.client("alice@example.com")
	getListsReq := tdf.NewWriter().
		List("ALST", tdf.TypeStruct, []*tdf.Writer{
			tdf.NewWriter().Int("FLGS", 1).Struct("LID", func(w *tdf.Writer) { w.String("LNM", "").Int("TYPE", ListTypeRecentPlayers) }).Int("LMS", 0).Int("PRID", 0),
			tdf.NewWriter().Int("FLGS", 0x15).Struct("LID", func(w *tdf.Writer) { w.String("LNM", "").Int("TYPE", ListTypeFriends) }).Int("LMS", 0).Int("PRID", 0),
		}).Int("MXRC", 0xFFFFFFFF).Int("OFRC", 0).Bytes()
	rid := alice.send(ComponentAssociationLists, CmdALGetLists, getListsReq)
	alice.reply(ComponentAssociationLists, CmdALGetLists, rid)
	alice.note(ComponentUserSessions, NotifyUserAdded)
	initStatus := decode(t, alice.note(ComponentUserSessions, NotifyUserUpdated))
	if flgs, _ := initStatus.Int("FLGS"); flgs != UserStatusKnown {
		t.Fatalf("initial offline status=%#x want %#x", flgs, UserStatusKnown)
	}

	// 1) Non-friend Bob logs in AFTER Alice without joining any chat room.
	// Alice must receive UserUpdated(FLGS=3) then PresenceNotification(CMAP=1).
	bob = ts.client("bob@example.com")
	upd := decode(t, alice.note(ComponentUserSessions, NotifyUserUpdated))
	if flgs, _ := upd.Int("FLGS"); flgs != UserStatusKnown|UserStatusOnline {
		t.Fatalf("login status=%#x want %#x", flgs, UserStatusKnown|UserStatusOnline)
	}
	ext := decode(t, alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate))
	if got := presenceVal(t, ext); got != 1 {
		t.Fatalf("login presence=%#x want 0x1", got)
	}

	// 2) Bob enters a match (0x20001) without sharing a room or being friends.
	rid = bob.send(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, updatePresencePayload(0x20001))
	bob.reply(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, rid)
	upd = decode(t, alice.note(ComponentUserSessions, NotifyUserUpdated))
	if flgs, _ := upd.Int("FLGS"); flgs != UserStatusKnown|UserStatusOnline {
		t.Fatalf("in-game status=%#x want %#x", flgs, UserStatusKnown|UserStatusOnline)
	}
	ext = decode(t, alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate))
	if got := presenceVal(t, ext); got != 0x20001 {
		t.Fatalf("in-game presence=%#x want 0x20001", got)
	}

	// 3) Server-side clearGamePresence (called on match Finish / Leave / Abort) immediately restores
	// Available (0x1) even before the client sends 0x30001/0x1, and sends FLGS=3 + CMAP=1.
	ts.s.clearGamePresence(bobID)
	upd = decode(t, alice.note(ComponentUserSessions, NotifyUserUpdated))
	if flgs, _ := upd.Int("FLGS"); flgs != UserStatusKnown|UserStatusOnline {
		t.Fatalf("post-match clear status=%#x want %#x", flgs, UserStatusKnown|UserStatusOnline)
	}
	ext = decode(t, alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate))
	if got := presenceVal(t, ext); got != 1 {
		t.Fatalf("post-match clear presence=%#x want 0x1", got)
	}

	// 4) clearGamePresence preserves non-default user status (Away = 2) when clearing spectating (0x40002).
	rid = bob.send(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, updatePresencePayload(0x40002))
	bob.reply(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, rid)
	alice.note(ComponentUserSessions, NotifyUserUpdated)
	ext = decode(t, alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate))
	if got := presenceVal(t, ext); got != 0x40002 {
		t.Fatalf("spectating+away presence=%#x want 0x40002", got)
	}
	ts.s.clearGamePresence(bobID)
	alice.note(ComponentUserSessions, NotifyUserUpdated)
	ext = decode(t, alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate))
	if got := presenceVal(t, ext); got != 2 {
		t.Fatalf("cleared spectating+away presence=%#x want 0x2", got)
	}

	// 5) Reconnect while old socket is still alive with stale 0x20001 clears presence back to 1.
	rid = bob.send(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, updatePresencePayload(0x20001))
	bob.reply(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, rid)
	alice.note(ComponentUserSessions, NotifyUserUpdated)
	alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate)

	bob2 := ts.client("bob@example.com")
	upd = decode(t, alice.note(ComponentUserSessions, NotifyUserUpdated))
	if flgs, _ := upd.Int("FLGS"); flgs != UserStatusKnown|UserStatusOnline {
		t.Fatalf("reconnect status=%#x want %#x", flgs, UserStatusKnown|UserStatusOnline)
	}
	ext = decode(t, alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate))
	if got := presenceVal(t, ext); got != 1 {
		t.Fatalf("reconnect presence=%#x want 0x1 (stale 0x20001 cleared)", got)
	}

	// Closing only the first socket does not mark Bob offline while bob2 is online.
	bob.c.Close()

	// Closing the last socket notifies Alice (even as a non-friend not in any room!): CMAP=0 then FLGS=1.
	bob2.c.Close()
	ext = decode(t, alice.note(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate))
	if got := presenceVal(t, ext); got != 0 {
		t.Fatalf("logout presence=%#x want 0x0", got)
	}
	upd = decode(t, alice.note(ComponentUserSessions, NotifyUserUpdated))
	if flgs, _ := upd.Int("FLGS"); flgs != UserStatusKnown {
		t.Fatalf("logout status=%#x want %#x", flgs, UserStatusKnown)
	}

	_ = aliceID
}

// Verifies that lookupUser returns CMAP[PresenceAttribute] and FLGS=3 (online) / FLGS=1 (offline)
// so looking up an online player in MatchInviteUI never wipes their cached CMAP presence or
// hides "Invite to game" / "Whisper user" in Friends List and Chat Rooms.
func TestLookupUserPreservesPresenceAndStatus(t *testing.T) {
	ts := newTCPServer(t, nil)
	alice := ts.client("alice@example.com")
	bob := ts.client("bob@example.com")
	bobID := bob.id

	// Online lookup by name (case-insensitive, like typing "bob" in MatchInviteUI)
	rid := alice.send(ComponentUserSessions, CmdUserSessionsLookupUser, UserIdentificationRequest(0, "BOB"))
	rep := decode(t, alice.reply(ComponentUserSessions, CmdUserSessionsLookupUser, rid))
	if flgs, _ := rep.Int("FLGS"); flgs != UserStatusKnown|UserStatusOnline {
		t.Fatalf("online lookup FLGS=%#x want %#x", flgs, UserStatusKnown|UserStatusOnline)
	}
	edat, ok := rep.Sub("EDAT")
	if !ok {
		t.Fatal("online lookup missing EDAT")
	}
	cmapField, ok := edat.Get("CMAP")
	if !ok {
		t.Fatal("online lookup EDAT missing CMAP")
	}
	entries := cmapField.Value.(*tdf.Map).Entries
	if len(entries) != 1 || entries[0].Key != int64(PresenceAttribute) || entries[0].Value != int64(1) {
		t.Fatalf("online lookup CMAP=%+v want {0x5550: 1}", entries)
	}

	// Bob enters a match -> lookupUser reports 0x20001
	rid = bob.send(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, updatePresencePayload(0x20001))
	bob.reply(ComponentUserSessions, CmdUserSessionsUpdateExtendedDataAttribute, rid)
	rid = alice.send(ComponentUserSessions, CmdUserSessionsLookupUser, UserIdentificationRequest(bobID, ""))
	rep = decode(t, alice.reply(ComponentUserSessions, CmdUserSessionsLookupUser, rid))
	edat, _ = rep.Sub("EDAT")
	cmapField, _ = edat.Get("CMAP")
	if v := cmapField.Value.(*tdf.Map).Entries[0].Value; v != int64(0x20001) {
		t.Fatalf("in-game lookup CMAP=%#x want 0x20001", v)
	}

	// Bob logs out -> lookupUser reports FLGS=1 (offline) and CMAP=0
	bob.c.Close()
	for ts.s.personaOnline(bobID) {
		// spin briefly until OnSessionEnd runs
	}
	rid = alice.send(ComponentUserSessions, CmdUserSessionsLookupUser, UserIdentificationRequest(bobID, ""))
	rep = decode(t, alice.reply(ComponentUserSessions, CmdUserSessionsLookupUser, rid))
	if flgs, _ := rep.Int("FLGS"); flgs != UserStatusKnown {
		t.Fatalf("offline lookup FLGS=%#x want %#x", flgs, UserStatusKnown)
	}
	edat, _ = rep.Sub("EDAT")
	cmapField, _ = edat.Get("CMAP")
	if v := cmapField.Value.(*tdf.Map).Entries[0].Value; v != int64(0) {
		t.Fatalf("offline lookup CMAP=%#x want 0x0", v)
	}
}

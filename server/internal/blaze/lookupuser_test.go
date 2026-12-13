package blaze

import (
	"encoding/hex"
	"strings"
	"testing"

	"dawngate/server/internal/fire"
	"dawngate/server/internal/store"
	"dawngate/server/internal/tdf"
	"dawngate/server/internal/tdf/tdfcheck"
)

// UserIdentificationRequest is a lookupUser request (Blaze::UserIdentification 0x012F1C70) with every member
// written, as the client's encoder does: by id, or by name with id 0.
func UserIdentificationRequest(id int64, name string) []byte {
	return tdf.NewWriter().Int("AID", 0).Int("ALOC", 0).Blob("EXBB", nil).Int("EXID", 0).Int("ID", id).
		String("NAME", name).Int("ORIG", 0).Bytes()
}

// A5b + presence fix: UserSessions::lookupUser's reply (Blaze::UserData) matches the client's member table,
// preserves CMAP[PresenceAttribute] so lookupUser never wipes a known user's cached presence, and sets
// UserStatusKnown in FLGS (3 online, 1 offline).
func TestLookupUserRepliesSchemaAndPresence(t *testing.T) {
	acct := store.Account{UserID: store.FirstUserID + 1}
	p := store.Persona{ID: store.FirstPersonaID + 1, Name: "second"}
	for _, c := range []struct {
		name     string
		online   bool
		presence int64
		wantFlgs int64
	}{
		{"online", true, 1, UserStatusKnown | UserStatusOnline},
		{"offline", false, 0, UserStatusKnown},
	} {
		got := UserDataReply(acct, p, c.online, c.presence, 0)
		tdfcheck.Require(t, "Blaze::UserData", got)
		st := decode(t, fire.Frame{Payload: got})
		if flgs, _ := st.Int("FLGS"); flgs != c.wantFlgs {
			t.Errorf("%s: FLGS=%#x want %#x", c.name, flgs, c.wantFlgs)
		}
		edat, ok := st.Sub("EDAT")
		if !ok {
			t.Fatalf("%s: missing EDAT", c.name)
		}
		cmapField, ok := edat.Get("CMAP")
		if !ok {
			t.Fatalf("%s: EDAT missing CMAP", c.name)
		}
		entries := cmapField.Value.(*tdf.Map).Entries
		if len(entries) != 1 || entries[0].Key != int64(PresenceAttribute) || entries[0].Value != c.presence {
			t.Errorf("%s: CMAP=%+v want {%#x: %#x}", c.name, entries, PresenceAttribute, c.presence)
		}
	}
}

// The PvP lobby's manual invite as the client sends it (MatchInviteUI 0x004E8A20 -> 0x00C8CDB0, static reading):
// "player" looks "second" up by name and gets its user (online, with CMAP presence); an unknown name gets
// USER_ERR_USER_NOT_FOUND; the lookup by id finds the same user.
func TestLookupUserByNameAndID(t *testing.T) {
	ps := newPipeSession(t)
	ps.loginAs("player@example.com", 0)
	two := ps.another()
	two.loginAs("second@example.com", 0)
	tdfcheck.Require(t, "Blaze::UserIdentification", ps.request("lookupuser_request"))

	checkReply := func(id uint32) {
		f := ps.next("lookupUser reply")
		if f.Component != ComponentUserSessions || f.Command != CmdUserSessionsLookupUser || f.Type != fire.Reply || f.ID != id {
			t.Fatalf("unexpected frame %+v", f)
		}
		st := payloadOf(t, "Blaze::UserData", f)
		if flgs, _ := st.Int("FLGS"); flgs != UserStatusKnown|UserStatusOnline {
			t.Errorf("FLGS=%#x want %#x", flgs, UserStatusKnown|UserStatusOnline)
		}
		edat, _ := st.Sub("EDAT")
		cmapField, ok := edat.Get("CMAP")
		if !ok || len(cmapField.Value.(*tdf.Map).Entries) != 1 || cmapField.Value.(*tdf.Map).Entries[0].Value != int64(1) {
			t.Errorf("CMAP=%+v want {0x5550: 1}", cmapField.Value)
		}
		user, _ := st.Sub("USER")
		if uid, _ := user.Int("ID"); uid != store.FirstPersonaID+1 {
			t.Errorf("USER.ID=%d want %d", uid, store.FirstPersonaID+1)
		}
	}

	ps.send(ComponentUserSessions, CmdUserSessionsLookupUser, 2, ps.request("lookupuser_request"))
	checkReply(2)

	unknown := strings.Replace(hex.EncodeToString(ps.request("lookupuser_request")), hex.EncodeToString([]byte("second")),
		hex.EncodeToString([]byte("nobody")), 1)
	raw, _ := hex.DecodeString(unknown)
	ps.send(ComponentUserSessions, CmdUserSessionsLookupUser, 3, raw)
	ps.expectError(ComponentUserSessions, CmdUserSessionsLookupUser, 3, ErrUserNotFound)

	byID := UserIdentificationRequest(store.FirstPersonaID+1, "")
	tdfcheck.Require(t, "Blaze::UserIdentification", byID)
	ps.send(ComponentUserSessions, CmdUserSessionsLookupUser, 4, byID)
	checkReply(4)

	two.client.Close()
	<-two.done
	log := ps.close()
	for _, want := range []string{
		"lookupUser id 0 name \"second\": persona 2000000002 \"second\" (online)",
		"lookupUser id 0 name \"nobody\": not found",
		"lookupUser id 2000000002 name \"\": persona 2000000002 \"second\" (online)",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q", want)
		}
	}
}

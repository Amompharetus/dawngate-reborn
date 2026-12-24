package blaze

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"dawngate/server/internal/content"
	"dawngate/server/internal/store"
)

func TestFriendsOf(t *testing.T) {
	st := store.New()
	b13bAccounts(t, st, true)
	raw, err := (&content.Content{Format: content.Format, Items: []content.Item{{CatalogID: 11, Name: "warlockknight", Title: "Fenmore"}},
		Shapers: []content.Shaper{{Name: "PC_WarlockKnight", CatalogID: 11}}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "content.json")
	if err := os.WriteFile(file, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := content.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, Content: c, Now: func() time.Time { return time.Unix(testTime+90, 0) }}
	fish := Portrait{Avatar: 0xE19AFE3B}
	second := store.FirstPersonaID + 1
	if _, err := st.Update(userOf(st, "second"), func(a *store.Account) { a.Avatar = 0xE19AFE3B }); err != nil {
		t.Fatal(err)
	}
	portrait := func(id int64) Portrait { p, _ := s.PortraitOf(id); return p }
	check := func(want ...FriendStatus) {
		t.Helper()
		if got, own, ok := s.FriendsOf(userOf(st, "player"), portrait); !ok || own != store.FirstPersonaID || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
	check(FriendStatus{Name: "second", State: "offline", Portrait: fish})
	s.msgs.online = map[int64][]*Conn{int64(second): {nil}}
	check(FriendStatus{Name: "second", State: "online", Portrait: fish}) // logged in, nothing set yet: Available (presenceOf)
	s.setPresence(int64(second), 0xFFFF)
	check(FriendStatus{Name: "second", State: "offline", Portrait: fish}) // its client shows it as offline
	s.setPresence(int64(second), 0x10001)
	check(FriendStatus{Name: "second", State: "online", Portrait: fish})
	hg := &hostedGame{s: s, game: Game{ID: 7}, mode: "pvp", state: GameStateInGame, inGameAt: time.Unix(testTime, 0),
		players: []*hostedPlayer{{p: Player{ID: int64(second)}}}}
	s.hosted.byID = map[int64]*hostedGame{7: hg}
	check(FriendStatus{Name: "second", State: "playing", Kind: "PvP match", Secs: 90, Portrait: fish})
	hg.players[0].shaper = "WarlockKnight"
	check(FriendStatus{Name: "second", State: "playing", Kind: "PvP match", Secs: 90, Shaper: "Fenmore", Portrait: fish})
	hg.inGameAt, hg.state = time.Time{}, GameStatePreGame
	check(FriendStatus{Name: "second", State: "playing", Kind: "PvP match", Portrait: fish}) // shaper select: not told
	if _, _, ok := s.FriendsOf(987654, portrait); ok {
		t.Error("a user id without an account has friends")
	}
}

func userOf(st *store.Store, name string) int64 {
	a, _, _ := st.PersonaByName(name)
	return a.UserID
}

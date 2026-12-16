package blaze

import (
	"testing"
	"time"

	"dawngate/server/internal/logging"
	"dawngate/server/internal/store"
)

func TestUnlockAllPerkPages(t *testing.T) {
	c := loadFixtureContent(t)
	lpID, ok := loadoutPageItemID(c)
	if !ok {
		t.Fatal("fixture content missing loadout page item")
	}

	st := store.New()
	var logBuf discardWriter
	s := &Server{
		Content: c,
		Store:   st,
		Log:     logging.New(&logBuf),
		Policy:  DefaultPolicy(),
	}
	s.Policy.PerkPages = 20

	// 1. Brand-new account gets all 20 pages for free without losing currency.
	acct1, _, err := st.Login("newplayer@example.com", time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	acct1 = s.grant(acct1)
	acct1 = s.ensurePages(acct1)
	if len(acct1.PerkPages) != 20 {
		t.Fatalf("new account pages = %d, want 20", len(acct1.PerkPages))
	}
	if got := loadoutPages(acct1, c); got != 20 {
		t.Fatalf("new account loadout page items = %d, want 20", got)
	}
	if acct1.EC != DefaultStartEC || acct1.PC != DefaultStartPC {
		t.Fatalf("currency changed: EC=%d PC=%d", acct1.EC, acct1.PC)
	}

	// 2. Existing account with 5 custom pages keeps all 5 intact, unlocks 6..20, and spends 0 currency.
	acct2, _, err := st.Login("veteran@example.com", time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	acct2, err = st.Update(acct2.UserID, func(a *store.Account) {
		a.Granted = true
		a.EC = 4321
		a.PC = 987
		a.Items = map[uint32]uint32{lpID: 5}
		a.PerkPages = []store.PerkPage{
			{ID: 1, Name: "Carry", Version: 4, Status: 1, Shapes: []store.PerkShape{{ID: 0x10000001, Cell: 0, Rotation: 1}}},
			{ID: 2, Name: "Tank", Version: 3, Status: 1},
			{ID: 3, Name: "Mage", Version: 2, Status: 1},
			{ID: 4, Name: "Jungle", Version: 5, Status: 1},
			{ID: 5, Name: "Support", Version: 2, Status: 1},
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	got := s.ensurePages(acct2)
	if len(got.PerkPages) != 20 {
		t.Fatalf("veteran pages = %d, want 20", len(got.PerkPages))
	}
	if n := loadoutPages(got, c); n != 20 {
		t.Fatalf("veteran loadout page items = %d, want 20", n)
	}
	if got.EC != 4321 || got.PC != 987 {
		t.Fatalf("veteran currency changed: EC=%d PC=%d", got.EC, got.PC)
	}
	wantNames := []string{"Carry", "Tank", "Mage", "Jungle", "Support"}
	for i, name := range wantNames {
		if got.PerkPages[i].Name != name || got.PerkPages[i].ID != uint32(i+1) {
			t.Errorf("existing page %d modified: %+v", i, got.PerkPages[i])
		}
	}
	if got.PerkPages[0].Version != 4 || len(got.PerkPages[0].Shapes) != 1 || got.PerkPages[0].Shapes[0].Rotation != 1 {
		t.Errorf("page 1 shapes/version modified: %+v", got.PerkPages[0])
	}
	for i := 5; i < 20; i++ {
		if got.PerkPages[i].ID != uint32(i+1) || got.PerkPages[i].Version != 1 {
			t.Errorf("unlocked page %d unexpected: %+v", i, got.PerkPages[i])
		}
	}

	// 3. Re-login is a no-op.
	again := s.ensurePages(got)
	if len(again.PerkPages) != 20 || again.PerkPages[0].Name != "Carry" || again.EC != 4321 {
		t.Fatalf("re-login altered account: pages=%d p1=%+v EC=%d", len(again.PerkPages), again.PerkPages[0], again.EC)
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

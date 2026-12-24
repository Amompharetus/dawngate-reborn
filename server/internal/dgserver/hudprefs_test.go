package dgserver

import (
	"path/filepath"
	"testing"
	"time"

	"dawngate/server/internal/store"
)

// The channel names a player by the persona's id, not the account's.
func TestHudPrefsByPersona(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "accounts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := st.Create(store.NewAccount{Name: "hudprefs", Persona: "HudPrefs"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := hudPrefs{st}
	id := a.Personas[0].ID
	if err := p.SetHudPref(id, "DGHudPortraits", "sides"); err != nil {
		t.Fatal(err)
	}
	if v := p.HudPref(id, "DGHudPortraits"); v != "sides" {
		t.Fatalf("got %q", v)
	}
}

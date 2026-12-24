// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package dgserver

import (
	"path/filepath"
	"testing"

	"dawngate/server/internal/guides"
	"dawngate/server/internal/store"
)

// SHOPGUIDES: a guide saved through the store comes back whole after a restart (the service's rows round trip).
func TestGuidesStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dg.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := guides.ParseItemList("dawngate-collitems\t2\nitem\tBasic_Power\tPower\tbasic\t340\t\t\n" +
		"item\tBlink\tBlink\tspell\t0\t\t\n")
	if err != nil {
		t.Fatal(err)
	}
	gs := guides.New(cat)
	gs.Public = guides.PublicOpen
	gs.Persist = storeGuides{st}
	g := guides.Guide{Shaper: "WarlockKnight", Role: "Hunter", Title: "Voluc Hunter", Vis: guides.Public,
		Sections: []guides.Section{{Title: "Core", Items: []guides.Item{{ID: "Basic_Power", Note: "rush"}}}},
		Spells:   []string{"Blink"}}
	id, err := gs.Save(1, g)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gs.Vote(2, id, 1); err != nil {
		t.Fatal(err)
	}
	if err := gs.Pin(2, "WarlockKnight", id); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d, err := st.LoadGuides()
	if err != nil {
		t.Fatal(err)
	}
	loaded, favs, pins := guideRows(d)
	gs2 := guides.New(cat)
	gs2.Load(loaded, favs, pins)
	back, err := gs2.Get(2, id)
	if err != nil || back.Title != "Voluc Hunter" || back.Votes != 1 || back.Sections[0].Items[0].Note != "rush" ||
		back.Spells[0] != "Blink" {
		t.Errorf("after the restart: %+v %v", back, err)
	}
	if m, _ := gs2.Match(2, "WarlockKnight", ""); m.Pinned != id || len(m.Guides) != 1 {
		t.Errorf("the pin after the restart: %+v", m)
	}
}

func TestGuideNames(t *testing.T) {
	for in, want := range map[string]string{"": "", "-": "-", " Decade , Amom ,, ": "Decade,Amom", " , ": ""} {
		if got := guideNames(in); got != want {
			t.Errorf("guideNames(%q) = %q, want %q", in, got, want)
		}
	}
}

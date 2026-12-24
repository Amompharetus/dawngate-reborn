// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package dgserver

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dawngate/server/internal/guides"
	"dawngate/server/internal/logging"
	"dawngate/server/internal/store"
)

// SHOPGUIDES: the project's guides go in once, as the author's public guides, and come back from the store; a seed
// guide its author deleted stays deleted; without the author's persona nothing is added.
func TestGuideSeed(t *testing.T) {
	var seed []guides.Guide
	if err := json.Unmarshal(decadeGuides, &seed); err != nil || len(seed) < 28 {
		t.Fatalf("the embedded seed: %d guides, %v", len(seed), err)
	}
	shapers := map[string]bool{}
	list := "dawngate-collitems\t2\n"
	seen := map[string]bool{}
	for _, g := range seed {
		shapers[g.Shaper] = true
		if len(g.Sections) > guides.MaxSections {
			t.Errorf("%s: %d sections", seedKey(g), len(g.Sections))
		}
		for _, s := range g.Sections {
			for _, it := range s.Items {
				if !seen[it.ID] {
					seen[it.ID] = true
					list += "item\t" + it.ID + "\t" + it.ID + "\tlegendary\t0\t\t\n"
				}
			}
		}
	}
	if len(shapers) < 28 {
		t.Errorf("seed covers %d Shapers", len(shapers))
	}
	for _, sp := range []string{"Blink", "Blitz", "Vanquish", "Wither", "Dispel", "Bastion", "Stasis", "Drain", "Tailwind"} {
		list += "item\t" + sp + "\t" + sp + "\tspell\t0\t\t\n"
	}
	cat, err := guides.ParseItemList(list)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "dg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := logging.New(io.Discard)
	cfg := config{guidesSeedAuthor: "Decade"}
	now := time.Unix(1797800000, 0)
	none := func(string) (int64, bool) { return 0, false }
	gs := guides.New(cat)
	if got := seedGuides(cfg, gs, cat, st, nil, none, now, log); len(got) != 0 {
		t.Fatalf("no author persona: %d added", len(got))
	}
	decade := func(n string) (int64, bool) { return 7, n == "Decade" }
	got := seedGuides(cfg, gs, cat, st, nil, decade, now, log)
	if len(got) != len(seed) {
		t.Fatalf("added %d of %d", len(got), len(seed))
	}
	for _, l := range got {
		if l.Owner != 7 || l.Guide.Vis != guides.Public || l.Guide.Author != "Decade" || !strings.HasPrefix(l.Guide.ID, "g") {
			t.Errorf("seed guide %+v", l.Guide)
		}
	}
	// the next start: the store has them, nothing more is added
	d, err := st.LoadGuides()
	if err != nil || len(d.Guides) != len(seed) {
		t.Fatalf("stored %d, %v", len(d.Guides), err)
	}
	loaded, _, _ := guideRows(d)
	if again := seedGuides(cfg, guides.New(cat), cat, st, loaded, decade, now, log); len(again) != 0 {
		t.Errorf("second start added %d", len(again))
	}
	// the author deletes one: it stays deleted
	if err := st.DeleteGuide(loaded[0].Guide.ID); err != nil {
		t.Fatal(err)
	}
	d, _ = st.LoadGuides()
	loaded, _, _ = guideRows(d)
	if again := seedGuides(cfg, guides.New(cat), cat, st, loaded, decade, now, log); len(again) != 0 {
		t.Errorf("a deleted seed guide came back (%d)", len(again))
	}
	// the shop's match lists them for the Shaper
	gs2 := guides.New(cat)
	gs2.Public = guides.PublicOpen
	gs2.Load(loaded, nil, nil)
	m, err := gs2.Match(9, "WarlockKnight", "")
	if err != nil || len(m.Guides) == 0 {
		t.Errorf("match for WarlockKnight: %+v %v", m, err)
	}
	if cfg.guidesSeed = "-"; len(seedGuides(cfg, guides.New(cat), cat, nil, nil, decade, now, log)) != 0 {
		t.Error(`--guides-seed - added guides`)
	}
}

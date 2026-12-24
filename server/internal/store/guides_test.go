// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package store

import (
	"path/filepath"
	"testing"
)

// SHOPGUIDES: guides, votes, favourites and pins survive a restart; a deleted guide takes its rows with it.
func TestGuides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dg.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	g := GuideRow{ID: "g1", Owner: 7, Shaper: "WarlockKnight", Role: "Hunter", Vis: "public", Body: `{"title":"x"}`, Updated: 100}
	if err := s.PutGuide(g); err != nil {
		t.Fatal(err)
	}
	if err := s.PutGuide(GuideRow{ID: "g2", Owner: 8, Shaper: "WarlockKnight", Role: "Hunter", Vis: "private", Body: "{}", Updated: 5}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.SetGuideVote("g1", 8, 1); err != nil || n != 1 {
		t.Fatalf("vote: %d %v", n, err)
	}
	if n, err := s.SetGuideVote("g1", 9, -1); err != nil || n != 0 {
		t.Fatalf("second vote: %d %v", n, err)
	}
	if n, err := s.SetGuideVote("g1", 9, 1); err != nil || n != 2 {
		t.Fatalf("changed vote: %d %v", n, err)
	}
	if _, err := s.SetGuideVote("g1", 9, 2); err == nil {
		t.Error("a vote of 2")
	}
	g.Body, g.Updated = `{"title":"y"}`, 200
	if err := s.PutGuide(g); err != nil { // an edit keeps the votes
		t.Fatal(err)
	}
	if err := s.SetGuideFav(8, "g1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGuidePin(8, "WarlockKnight", "g1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGuideHidden("g1", true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d, err := s.LoadGuides()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Guides) != 2 || d.Guides[0].Votes != 2 || d.Guides[0].Body != `{"title":"y"}` || !d.Guides[0].Hidden ||
		d.Guides[0].Updated != 200 || d.Guides[1].Vis != "private" {
		t.Errorf("guides %+v", d.Guides)
	}
	if len(d.Votes) != 2 || len(d.Favs) != 1 || len(d.Pins) != 1 || d.Pins[0].Guide != "g1" {
		t.Errorf("votes %+v favs %+v pins %+v", d.Votes, d.Favs, d.Pins)
	}
	if err := s.DeleteGuide("g1"); err != nil {
		t.Fatal(err)
	}
	d, _ = s.LoadGuides()
	if len(d.Guides) != 1 || len(d.Votes) != 0 || len(d.Favs) != 0 || len(d.Pins) != 0 {
		t.Errorf("after the delete: %+v", d)
	}
	if err := s.SetGuidePin(8, "WarlockKnight", ""); err != nil {
		t.Error(err)
	}
}

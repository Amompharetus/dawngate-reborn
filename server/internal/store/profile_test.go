package store

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// What the Profile page reads: matches by id with every seat, the newest id, the inventories, the other players.
func TestProfileReads(t *testing.T) {
	s := New()
	t0 := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	a, _ := login(t, s, "a@x", t0)
	b, _ := login(t, s, "b@x", t0)
	pa, pb := a.Personas[0].ID, b.Personas[0].ID
	if _, err := s.Update(b.UserID, func(a *Account) { a.Personas[0].Name = "Bravo" }); err != nil {
		t.Fatal(err)
	}
	if id, err := s.NewestMatch(pa); id != 0 || err != nil {
		t.Errorf("no match yet: %d %v", id, err)
	}
	for i, who := range [][]int64{{pa, pb}, {pb}, {pa}} {
		m := testMatch(int64(i+1), t0.Add(time.Duration(i)*time.Hour), who...)
		if i == 0 {
			m.Seats[0].Inventory = json.RawMessage(`[5,0,0,0,0,0,7,0,0,0,0]`)
		}
		if _, err := s.InsertMatch(m); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := s.NewestMatch(pa); id != 3 || err != nil {
		t.Errorf("newest: %d %v", id, err)
	}
	ms, err := s.MatchesByID([]int64{1, 3, 99})
	if err != nil || !reflect.DeepEqual(matchIDs(ms), []int64{3, 1}) || len(ms[1].Seats) < 2 {
		t.Errorf("MatchesByID: %v %v", matchIDs(ms), err)
	}
	if ms, err := s.MatchesByID(nil); len(ms) != 0 || err != nil {
		t.Errorf("no ids: %v %v", ms, err)
	}
	if _, err := s.MatchesByID(make([]int64, MaxMatchPage+1)); err == nil {
		t.Error("more ids than a page passed")
	}
	inv, err := s.Inventories(pa)
	if err != nil || !reflect.DeepEqual(inv, map[int64][]int64{1: {5, 0, 0, 0, 0, 0, 7, 0, 0, 0, 0}}) {
		t.Errorf("Inventories: %v %v", inv, err)
	}
	c, err := s.Companions(pa)
	if err != nil || len(c) != 1 || c[0].MatchID != 1 || c[0].PersonaID != pb || c[0].Name != "Bravo" || c[0].Noun != ms[1].Seats[1].Noun {
		t.Errorf("Companions: %+v %v", c, err)
	}
	if err := s.DeleteAccount(b.UserID); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Companions(pa); err != nil || len(c) != 0 {
		t.Errorf("a deleted account is named: %+v %v", c, err)
	}
}

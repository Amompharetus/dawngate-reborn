// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package blaze

import (
	"testing"

	"dawngate/server/internal/gmshost"
)

// HUDWELLS: a heartbeat's well locks reach the match's humans on a change, not on every heartbeat's countdown.
func TestNoteWellsSendsOnChange(t *testing.T) {
	var sent [][]gmshost.WellLock
	var to [][]int64
	s := &Server{HudWells: func(users []int64, w []gmshost.WellLock) {
		to = append(to, users)
		sent = append(sent, w)
	}}
	hg := &hostedGame{s: s, players: []*hostedPlayer{
		{p: Player{ID: 11}}, {p: Player{ID: 12}, removed: true}, {p: Player{ID: 13}},
	}}
	beat := func(a, b int64) { hg.noteWells([]gmshost.WellLock{{Team: 1, UnlockSec: a}, {Team: 2, UnlockSec: b}}) }
	beat(900, 900) // the first report
	beat(895, 895) // the countdown: nothing new
	beat(890, 890)
	hg.noteWells(nil) // an older host: nothing
	beat(885, 240)    // a capture relocked the red well
	if len(sent) != 2 {
		t.Fatalf("sent %d times, want 2: %v", len(sent), sent)
	}
	if sent[1][1].UnlockSec != 240 || len(to[0]) != 2 || to[0][0] != 11 || to[0][1] != 13 {
		t.Fatalf("got %v to %v", sent, to)
	}
	hg.noteWells([]gmshost.WellLock{{Team: 2, UnlockSec: 885}, {Team: 2, UnlockSec: 238}}) // blue's well taken
	if len(sent) != 3 {
		t.Fatalf("an owner change was not sent: %v", sent)
	}
}

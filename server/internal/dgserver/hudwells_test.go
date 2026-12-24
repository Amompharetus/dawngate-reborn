// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package dgserver

import (
	"encoding/json"
	"io"
	"testing"

	"dawngate/server/internal/gmshost"
	"dawngate/server/internal/hudstate"
	"dawngate/server/internal/logging"
	"dawngate/server/internal/uichannel"
)

type wellsUI struct{ sent map[int64]any }

func (u *wellsUI) Handle(string, uichannel.Handler) {}
func (u *wellsUI) Send(user int64, event string, data any) bool {
	if event == "hud.wells" {
		u.sent[user] = data
	}
	return true
}

// HUDWELLS: the host's team numbers become the crest's sides, and every player gets the same hud.wells.
func TestHudWellsPublish(t *testing.T) {
	ui := &wellsUI{sent: map[int64]any{}}
	h := hudstate.New()
	h.Attach(ui)
	hudWells(h, logging.New(io.Discard))([]int64{5, 6}, []gmshost.WellLock{{Team: 1, UnlockSec: 0}, {Team: 2, UnlockSec: 240}})
	b, _ := json.Marshal(ui.sent[6])
	if want := `{"wells":[{"team":"blue","unlock":0},{"team":"red","unlock":240}]}`; string(b) != want || ui.sent[5] == nil {
		t.Fatalf("got %s, want %s", b, want)
	}
}

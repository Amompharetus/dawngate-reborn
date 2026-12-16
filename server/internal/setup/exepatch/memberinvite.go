package exepatch

import "bytes"

// Member-invite patch: allows any non-host member of a Custom, Practice, or Versus (PvP party) lobby
// to see and use "Invite to game" in the right-click context menu (Friends list, Chat rooms, etc.).
//
// In Dawngate.exe (build 854), Global.BuildPlayerContextMenu (0x004ADDF0) and
// Global.HandlePlayerContextMenu (0x004AE230) each gate invite options 0x100 (PvP/Practice party)
// and 0x800 (Custom/Practice game lobby) on IsAdmin / IsPlayerAdmin:
//   - 0x004AE0F3: 74 17             (je 0x004AE10C after playgroup member->IsAdmin())
//   - 0x004AE1B1: 74 17             (je 0x004AE1CA after game->IsPlayerAdmin())
//   - 0x004AE660: 0F 84 B6 01 00 00 (je 0x004AE81C after playgroup member->IsAdmin())
//   - 0x004AE6E2: 0F 84 34 01 00 00 (je 0x004AE81C after game->IsPlayerAdmin())
//
// NOPing those 4 admin branches preserves every other safety check (must be in the lobby/party,
// target must be online, not self, not blocked, and not already in the lobby/party).
func memberInviteSites() []dragGrabSite {
	return []dragGrabSite{
		{0x004AE0F3, mustHex("7417"), mustHex("9090")},
		{0x004AE1B1, mustHex("7417"), mustHex("9090")},
		{0x004AE660, mustHex("0f84b6010000"), mustHex("909090909090")},
		{0x004AE6E2, mustHex("0f8434010000"), mustHex("909090909090")},
	}
}

// describeMemberInvite is Description["memberinvite"]: "on", "as-shipped", or "unknown".
func describeMemberInvite(img *peImage) string {
	allOrig, allNew := true, true
	for _, s := range memberInviteSites() {
		got, err := img.bytesAt(s.va, len(s.orig))
		if err != nil {
			return "unknown"
		}
		if !bytes.Equal(got, s.orig) {
			allOrig = false
		}
		if !bytes.Equal(got, s.new) {
			allNew = false
		}
	}
	if allOrig {
		return "as-shipped"
	}
	if allNew {
		return "on"
	}
	return "unknown"
}

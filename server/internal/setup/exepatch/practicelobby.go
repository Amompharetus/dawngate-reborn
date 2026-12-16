package exepatch

import "bytes"

// Practice-group two-team lobby patch: opens the 10-slot two-team CustomMatchLobbyUI (content 7,
// factory 0x00428210) instead of the 5-slot single-team PracticeGroupLobbyUI (content 13, factory
// 0x0048C290) whenever a Practice Group game (type 4, GameFlags 0x412) is created, joined, or
// returned to in MainMenuUI.
//
// This gives Practice Group lobbies 5 Mortal + 5 Spirit player slots, full host drag-and-drop team
// and slot reordering via cGameRosterManager / swapPlayersTeam, and full invite support for both
// the host and invited members while keeping BotsFillTeams (0x400) intact.
func practiceLobbySites() []dragGrabSite {
	return []dragGrabSite{
		// Play tab / return to lobby (0x004DD88E..0x004DD8AB)
		{0x004DD88E, mustHex("83be382500000d"), mustHex("83be3825000007")},
		{0x004DD8A7, mustHex("6a0d"), mustHex("6a07")},
		{0x004DD8AB, mustHex("e8e0e9faff"), mustHex("e860a9f4ff")},
		// OnGameCreated (0x004DDB92..0x004DDBB8)
		{0x004DDB92, mustHex("83bfa00100000d"), mustHex("83bfa001000007")},
		{0x004DDBB0, mustHex("6a0d"), mustHex("6a07")},
		{0x004DDBB8, mustHex("e8d3e6faff"), mustHex("e853a6f4ff")},
		// OnGameJoined (0x004DDC6D..0x004DDC93)
		{0x004DDC6D, mustHex("83bfa00100000d"), mustHex("83bfa001000007")},
		{0x004DDC8B, mustHex("6a0d"), mustHex("6a07")},
		{0x004DDC93, mustHex("e8f8e5faff"), mustHex("e878a5f4ff")},
		// OnReturnFromGame (0x004DDED9..0x004DDEFC)
		{0x004DDED9, mustHex("83be382500000d"), mustHex("83be3825000007")},
		{0x004DDEF4, mustHex("6a0d"), mustHex("6a07")},
		{0x004DDEFC, mustHex("e88fe3faff"), mustHex("e80fa3f4ff")},
	}
}

// describePracticeLobby is Description["practicelobby"]: "on", "as-shipped", or "unknown".
func describePracticeLobby(img *peImage) string {
	allOrig, allNew := true, true
	for _, s := range practiceLobbySites() {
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

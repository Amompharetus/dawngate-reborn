package exepatch

import (
	"bytes"
	"encoding/binary"
)

// Dynamic Music Victory / Defeat stingers on match end (GameOverState::OnGameOver) and clean
// dual-track stop on post-game exit (GameOverState::Exit).
//
// In Audio_Wwise/In_Game.bnk, Play_In_Game_Music_Default (0xA81A9B5E) drives MusicSwitchCntr 0x253DC199
// on Wwise StateGroup match_status (0x37890DC5), which includes authored 13.5-16.4s transition segments from
// all 5 in-match states into Victory (0xA1ED3A41) and Defeat (0x5F0071F4) (loopCount=1 -> plays once cleanly).
// However, the shipped Set_Music_State_Victory/Defeat Wwise events set music_intensity (for Play_Prototype_Music),
// NOT match_status.
//
// Two hooks share .dgx piece "gameovermusic" (0x11E0, room 0x0C0):
//  1. GameOverState::OnGameOver (0x00543664, 6 bytes: push esi; call 0x008EF1E0): runs once when C1 01
//     arrives for every match ending (Guardian death, surrender, team-left surrender, or custom MapRules)
//     for both players and spectators:
//       - Clears classicMusicInMatch & classicMusicPendingEvent in .tls so pending mid-match music swaps or
//         Options menu toggles during GameOverState cannot interfere with the stinger.
//       - Guards on g_bWwiseInitialized (0x01979290) and g_pAudioMgr (0x01BFF094) so -nosound never crashes.
//       - Leaves Classic Music (OptionClassicMusic == 1) completely untouched.
//       - When Dynamic Music is active, calls AK::SoundEngine::SetState(match_status, victory|defeat) directly:
//           * Spectators (IsLocalPlayerSpectator() != 0) -> Victory (resolves their |W| positive ramp).
//           * Winning players (winningTeam == localPlayerTeam) -> Victory.
//           * Losing players (winningTeam != localPlayerTeam) -> Defeat.
//  2. GameOverState::Exit (0x00542DED, 5 bytes: call 0x00656D50 Audio_PostEventByID): clears in-match/pending
//     flags and stops both Stop_In_Game_Music_Default and Stop_Prototype_Music (via classicMusicBypass=1) so
//     toggling Classic Music in Options during post-game can never leave a track playing in the lobby.
const (
	gameOverMusicSite   = 0x00543664 // push esi; call 0x008EF1E0 (6 bytes) in GameOverState::OnGameOver
	gameOverMusicResume = 0x0054366A // add esp, 4
	gameOverMusicGetSim = 0x008EF1E0 // displaced call target
	gameOverExitSite    = 0x00542DED // call 0x00656D50 (5 bytes) in GameOverState::Exit
	isLocalSpectatorFn  = 0x0066D010 // cdecl: bool IsLocalPlayerSpectator()
	wwiseInitFlagVA     = 0x01979290 // uint8: non-zero when Wwise sound engine is initialized
	wwiseAudioMgrVA     = 0x01BFF094 // CAkAudioMgr* read by AK::SoundEngine::SetState
	wwiseSetStateFn     = 0x00FDF7F0 // cdecl: AK::SoundEngine::SetState(AkStateGroupID, AkStateID)

	wwGroupMatchStatus = 0x37890DC5 // Wwise StateGroup: match_status
	wwStateVictoryID   = 0xA1ED3A41 // Wwise State: victory
	wwStateDefeatID    = 0x5F0071F4 // Wwise State: defeat
)

var (
	gameOverMusicOrig = mustHex("56e876bb3a00") // push esi; call 0x008EF1E0
	gameOverExitOrig  = mustHex("e85e3f1100")   // call 0x00656D50 from 0x00542DED
)

type gameOverMusicLayout struct {
	code    []byte
	enterOf uint32
	exitOf  uint32
}

func buildGameOverMusic() gameOverMusicLayout {
	va, room, _ := dgxPieceAt("gameovermusic")
	var c []byte
	labels := map[string]int{}
	type fixup struct {
		at, size int
		label    string
	}
	var fixups []fixup
	emit := func(h string, tail ...[]byte) {
		c = append(c, mustHex(h)...)
		for _, t := range tail {
			c = append(c, t...)
		}
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}
	short := func(op, lbl string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 1, lbl})
		c = append(c, 0)
	}
	label := func(name string) { labels[name] = len(c) }

	// ---- 1. GameOverState::OnGameOver hook (from 0x00543664) ----
	// Entry: [esp+0x0D] = winningTeam (1 or 2), [esp+0x0E] = localPlayerTeam (1 or 2),
	// esi = clientSim, edi = GameOverState*, ebx = 0. Preserves ebx, esi, edi, ebp.
	enterOf := uint32(len(c))
	emit("c605", le32(classicMusicInMatch), []byte{0})    // mov byte ptr [classicMusicInMatch], 0
	emit("c705", le32(classicMusicPendingEvent), le32(0)) // mov dword ptr [classicMusicPendingEvent], 0
	emit("803d", le32(wwiseInitFlagVA), []byte{0})        // cmp byte ptr [g_bWwiseInitialized], 0
	short("74", "go_resume")                              // je go_resume
	emit("833d", le32(wwiseAudioMgrVA), []byte{0})        // cmp dword ptr [g_pAudioMgr], 0
	short("74", "go_resume")                              // je go_resume
	// Read OptionClassicMusic via ConfigManager::GetOption (0 = Dynamic, 1 = Classic)
	to("e8", getConfigMgr)                                // call GetConfigManager() -> eax
	emit("85c0")                                          // test eax, eax
	short("74", "go_dyn")                                 // jz go_dyn (default Dynamic)
	emit("68", le32(classicMusicKey))                     // push OptionClassicMusic
	emit("8bc8" + "8b11")                                 // mov ecx, eax; mov edx, [ecx]
	emit("ff5234")                                        // call dword ptr [edx+0x34] (GetOption, thiscall ret 4)
	emit("83f801")                                        // cmp eax, 1
	short("74", "go_resume")                              // je go_resume (Classic Music stays untouched)
	label("go_dyn")
	to("e8", isLocalSpectatorFn)                          // call IsLocalPlayerSpectator() -> al
	emit("84c0")                                          // test al, al
	short("75", "go_victory")                             // jnz go_victory (Spectator -> Victory stinger)
	emit("8a44240d")                                      // mov al, byte ptr [esp+0x0D] (winningTeam)
	emit("3a44240e")                                      // cmp al, byte ptr [esp+0x0E] (localPlayerTeam)
	short("74", "go_victory")                             // je go_victory
	emit("b8", le32(wwStateDefeatID))                     // mov eax, defeat (0x5F0071F4)
	short("eb", "go_setstate")
	label("go_victory")
	emit("b8", le32(wwStateVictoryID))                    // mov eax, victory (0xA1ED3A41)
	label("go_setstate")
	emit("50")                                            // push eax (AkStateID)
	emit("68", le32(wwGroupMatchStatus))                  // push match_status (0x37890DC5)
	to("e8", wwiseSetStateFn)                             // call AK::SoundEngine::SetState (cdecl)
	emit("83c408")                                        // add esp, 8
	label("go_resume")
	emit("56")                                            // push esi (displaced)
	to("e8", gameOverMusicGetSim)                         // call 0x008EF1E0 (displaced)
	to("e9", gameOverMusicResume)                         // jmp 0x0054366A

	// ---- 2. GameOverState::Exit hook (called from 0x00542DED, __cdecl(eventID, 0)) ----
	exitOf := uint32(len(c))
	emit("c605", le32(classicMusicInMatch), []byte{0})    // mov byte ptr [classicMusicInMatch], 0
	emit("c705", le32(classicMusicPendingEvent), le32(0)) // mov dword ptr [classicMusicPendingEvent], 0
	emit("c605", le32(classicMusicBypass), []byte{1})     // mov byte ptr [classicMusicBypass], 1
	emit("6a00" + "68", le32(wwStopDynamic))              // push 0; push Stop_In_Game_Music_Default
	to("e8", audioPostByID)                               // call Audio_PostEventByID
	emit("6a00" + "68", le32(wwStopProto))                // push 0; push Stop_Prototype_Music
	to("e8", audioPostByID)                               // call Audio_PostEventByID
	emit("83c410")                                        // add esp, 16
	emit("c605", le32(classicMusicBypass), []byte{0})     // mov byte ptr [classicMusicBypass], 0
	emit("c3")                                            // ret

	for _, f := range fixups {
		rel := labels[f.label] - (f.at + f.size)
		if f.size == 1 {
			if rel < -128 || rel > 127 {
				panic("gameovermusic: short jump to " + f.label + " out of range")
			}
			c[f.at] = byte(int8(rel))
		} else {
			binary.LittleEndian.PutUint32(c[f.at:], uint32(int32(rel)))
		}
	}
	if uint32(len(c)) > room {
		panic("gameovermusic: cave exceeds .dgx room")
	}
	return gameOverMusicLayout{code: c, enterOf: enterOf, exitOf: exitOf}
}

func gameOverMusicCode() []byte {
	return buildGameOverMusic().code
}

func gameOverMusicSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("gameovermusic")
	lay := buildGameOverMusic()
	enterJmp := append(append([]byte{0xE9}, le32((va+lay.enterOf)-(gameOverMusicSite+5))...), 0x90)
	exitCall := append([]byte{0xE8}, le32((va+lay.exitOf)-(gameOverExitSite+5))...)
	return []dragGrabSite{
		{gameOverMusicSite, gameOverMusicOrig, enterJmp},
		{gameOverExitSite, gameOverExitOrig, exitCall},
	}
}

// describeGameOverMusic is Description["gameovermusic"]: "on", "as-shipped", or "unknown".
func describeGameOverMusic(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range gameOverMusicSites() {
		got, err := img.bytesAt(s.va, len(s.orig))
		if err != nil {
			return "unknown"
		}
		orig = orig && bytes.Equal(got, s.orig)
		patched = patched && bytes.Equal(got, s.new)
	}
	if orig {
		return "as-shipped"
	}
	if patched {
		va, _, _ := dgxPieceAt("gameovermusic")
		code := gameOverMusicCode()
		if got, err := img.bytesAt(va, len(code)); err == nil && bytes.Equal(got, code) {
			return "on"
		}
	}
	return "unknown"
}

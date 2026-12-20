package exepatch

import (
	"bytes"
	"encoding/binary"
	"math"
)

// In-game Frame rate limit (OptionFrameRateLimit, FNV-1 = 0x96C4FFC0), HUD Scale (OptionHudScale,
// FNV-1 = 0x8BCFBBED), and Classic Music (OptionClassicMusic, FNV-1 = 0x8A1C1247) options.
//
// Four hooks share the .dgx piece "fpslimit" and a 24-byte writable .tls staging block at 0x01C00110:
//  1. FrameLimiter (0x006B1B0C, 8 bytes): when no -fps: command-line flag overrides it, reads the live
//     OptionFrameRateLimit preset index (0..7) directly from ConfigManager::GetOption and writes the matching
//     float from {30, 60, 100, 120, 144, 165, 240, 360} into the live foreground FPS cap float [0x01978A78].
//  2. OptionsUI_SaveSettings (0x004D66F6, 5 bytes): right before ConfigManager::CommitOptions(), commits
//     any staged OptionFrameRateLimit / OptionHudScale / OptionClassicMusic values from .tls via SetOption
//     (0x004D59D0). When OptionClassicMusic changes while in-match (classicMusicInMatch == 1), immediately
//     swaps the live soundtrack between Play_Prototype_Music and Play_In_Game_Music_Default.
//  3. Global.ForceTranslateString (0x004B68A0, 9 bytes): intercepts magic "^DG!..." commands from any
//     Scaleform movie (Options_GameSettings.gfx, Options_Graphics.gfx, Options_Sound.gfx, UIRuntime.gfx):
//       - "^DG!HudScale"  -> reads ConfigManager::GetOption(OptionHudScale), returns "0".."7" (default "3")
//       - "^DG!FpsLimit"  -> reads ConfigManager::GetOption(OptionFrameRateLimit), returns "0".."7" (default "6")
//       - "^DG!Music"     -> reads ConfigManager::GetOption(OptionClassicMusic), returns "0" or "1" (default "0")
//       - "^DG!SF0".."7"  -> stages pending FPS limit index 0..7 in .tls, returns "1"
//       - "^DG!SH0".."7"  -> stages pending HUD scale index 0..7 in .tls, returns "1"
//       - "^DG!SM0".."1"  -> stages pending Classic Music flag 0..1 in .tls, returns "1"
//       - "^DG!CF"        -> clears pending FPS limit dirty flag in .tls, returns "0"
//       - "^DG!CH"        -> clears pending HUD scale dirty flag in .tls, returns "0"
//       - "^DG!CM"        -> clears pending Classic Music dirty flag in .tls, returns "0"
//  4. Wwise_PostEvent (0x006BEAA0, 8 bytes): intercepts all Wwise PostEvent(gameObj, eventID, ...) calls:
//       - Tracks classicMusicInMatch on Play_In_Game_Music_Default / Stop_In_Game_Music_Default.
//       - When OptionClassicMusic == 1:
//           * Play_In_Game_Music_Default -> plays Play_Prototype_Music on match entry (drops duplicate
//             server Music_Start_Dynamic once in-match).
//           * Stop_In_Game_Music_Default -> stops Play_Prototype_Music on match end/exit.
//           * Stop_Prototype_Music (from server Music_Stop_Prototype while in-match) -> dropped.
//           * All 7 Set_Music_State_* / Set_Music_Intensity_* momentum/intensity events -> dropped.
const (
	fpsLimitKey     = 0x96C4FFC0 // FNV-1 of "optionframeratelimit"
	hudScaleKey     = 0x8BCFBBED // FNV-1 of "optionhudscale"
	classicMusicKey = 0x8A1C1247 // FNV-1 of "optionclassicmusic"

	fpsLimitState             = 0x01C00110 // in .tls's slack after wardBushState (0x01C00100..0x01C0010F)
	fpsLimitStateRoom         = 0x28       // 0x18 for fps/hud/music + 0x10 for QPC pacer (qpf + nextDeadline)
	fpsPendingDirty           = fpsLimitState + 0  // uint8: 1 when Options UI staged a new FPS limit index
	fpsPendingIdx             = fpsLimitState + 1  // uint8: staged FPS preset index (0..7)
	hudPendingDirty           = fpsLimitState + 2  // uint8: 1 when Options UI staged a new HUD scale index
	hudPendingIdx             = fpsLimitState + 3  // uint8: staged HUD preset index (0..7)
	classicMusicPendingDirty  = fpsLimitState + 4  // uint8: 1 when Audio Options staged Classic Music toggle
	classicMusicPendingVal    = fpsLimitState + 5  // uint8: staged Classic Music value (0=Dynamic, 1=Classic)
	classicMusicInMatch       = fpsLimitState + 6  // uint8: 1 while inside a match (DungeonState/SpectatorState)
	classicMusicBypass        = fpsLimitState + 7  // uint8: 1 during mid-match swap Audio_PostEventByID calls
	classicMusicPendingEvent  = fpsLimitState + 8  // uint32: >1 = Play event after 1s fade; 1 = replay dynamic state after 10.3s intro
	classicMusicPendingTick   = fpsLimitState + 12 // uint32: GetTickCount() deadline for pending action
	classicMusicLastState     = fpsLimitState + 16 // uint32: latest server Set_Music_State_* event ID in current match
	classicMusicLastIntensity = fpsLimitState + 20 // uint32: latest server Set_Music_Intensity_* event ID in current match

	fpsLimSite    = 0x006B1B0C // movss xmm0, [0x011E2A20] (8 bytes)
	fpsLimResume  = 0x006B1B14
	fpsPacerSite  = 0x006B1B23 // movss xmm0, [0x011C4EE8] (8 bytes) in FrameLimiter sleep block
	fpsPacerRet   = 0x006B1B7C // pop ecx; ret epilogue of FrameLimiter
	fpsBgFloat    = 0x01978A74 // live background FPS cap float in FrameLimiter
	fpsFgFloat    = 0x01978A78 // live foreground FPS cap float in FrameLimiter

	fpsQpfLo      = 0x01C00128 // uint32: cached QPF low32 (in .tls slack after fpsLimitState)
	fpsQpfHi      = 0x01C0012C // uint32: cached QPF high32
	fpsNextLo     = 0x01C00130 // uint32: next frame QPC deadline low32
	fpsNextHi     = 0x01C00134 // uint32: next frame QPC deadline high32

	iatQPC        = 0x011AC08C // KERNEL32.dll!QueryPerformanceCounter IAT slot
	iatQPF        = 0x011AC0E4 // KERNEL32.dll!QueryPerformanceFrequency IAT slot
	iatSleep      = 0x011AC0F8 // KERNEL32.dll!Sleep IAT slot

	fpsSaveSite = 0x004D66F6 // call 0x00A6F930 before CommitOptions in OptionsUI_SaveSettings (5 bytes)
	fpsSaveRes  = 0x004D66FB

	ftsSite     = 0x004B68A0 // cmp eax, ebx; jne +5; mov eax, 0x11ba850 in Global.ForceTranslateString (9 bytes)
	ftsResume   = 0x004B68A9 // push eax
	ftsRet      = 0x004B69AE // clean SEH/frame epilogue in Global.ForceTranslateString
	ftsEmptyStr = 0x011BA850 // "" fallback when args[0] string ptr is NULL

	wwisePostSite   = 0x006BEAA0 // xor eax, eax; cmp byte ptr [0x01979290], al (8 bytes) in Wwise_PostEvent
	wwisePostResume = 0x006BEAA8 // je 0x006BEAE1
	audioPostByID   = 0x00656D50 // cdecl: Audio_PostEventByID(uint32 eventID, uint32 arg2)
	wwiseExecAction = 0x00FE1740 // cdecl: AK::SoundEngine::ExecuteActionOnEvent(eventID, actionType, gameObj, fadeMs, curve)
	iatGetTickCount = 0x011AC148 // KERNEL32.dll!GetTickCount IAT slot (stdcall, 0 args -> eax ms)
	audioPostRet    = 0x00656DA5 // return address inside Audio_PostEventByID after call 0x006BEAA0
	stopProtoRet1   = 0x00542DF2 // GameOverState exit Stop_Prototype_Music return address
	stopProtoRet2   = 0x00545225 // DungeonState exit Stop_Prototype_Music return address
	stopProtoRet3   = 0x0054878C // SpectatorState exit Stop_Prototype_Music return address

	getConfigMgr = 0x00A6F930 // cdecl: ConfigManager* GetConfigManager()
	setOptionFn  = 0x004D59D0 // cdecl: SetOption(uint32 optionId, uint32 settingIdx)

	fpsDefaultIdx  = 6 // index 6 = 240 FPS in {30, 60, 100, 120, 144, 165, 240, 360}
	hudDefaultIdx  = 3 // index 3 = 100% in {75, 80, 90, 100, 110, 125, 140, 150}%
	fpsPresetCount = 8

	// Wwise FNV-1 event IDs (all verified in Audio_Wwise/In_Game.bnk)
	wwPlayProto    = 0x47FF7938 // Play_Prototype_Music
	wwStopProto    = 0x64EDF93A // Stop_Prototype_Music
	wwPlayDynamic  = 0xA81A9B5E // Play_In_Game_Music_Default
	wwStopDynamic  = 0xB9049A70 // Stop_In_Game_Music_Default
	wwStateLosing  = 0xFC68A9EA // Set_Music_State_Losing
	wwStateDisadv  = 0x7708B2B7 // Set_Music_State_Disadvantage
	wwStateNeutral = 0x3DF5A231 // Set_Music_State_Neutral
	wwStateAdv     = 0x7BDC8CB3 // Set_Music_State_Advantage
	wwStateWinning = 0xFA70B3F4 // Set_Music_State_Winning
	wwIntLow       = 0x03D1B076 // Set_Music_Intensity_Low
	wwIntHigh      = 0xD6979634 // Set_Music_Intensity_High
)

var (
	fpsLimOrig    = mustHex("f30f1005202a1e01")   // movss xmm0, dword ptr [0x011E2A20]
	fpsPacerOrig  = mustHex("f30f1005e84e1c01")   // movss xmm0, dword ptr [0x011C4EE8] (1000.0f)
	fpsSaveOrig   = mustHex("e835925900")         // call 0x00A6F930 from 0x004D66F6
	ftsOrig       = mustHex("3bc37505b850a81b01") // cmp eax,ebx; jne +5; mov eax,0x011BA850
	wwisePostOrig = mustHex("33c0380590929701")   // xor eax,eax; cmp byte ptr [0x01979290],al

	fpsPresetFloats = [fpsPresetCount]float32{30, 60, 100, 120, 144, 165, 240, 360}
)

type fpsLimitLayout struct {
	code     []byte
	limOff   uint32
	saveOff  uint32
	ftsOff   uint32
	wwiseOff uint32
}

func buildFPSLimit() fpsLimitLayout {
	va, room, _ := dgxPieceAt("fpslimit")
	var c []byte
	labels := map[string]int{}
	type fixup struct {
		at, size int
		label    string
		abs      bool // true = write va + labels[label] instead of relative branch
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
	short := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 1, label, false})
		c = append(c, 0)
	}
	near := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 4, label, false})
		c = append(c, 0, 0, 0, 0)
	}
	absAddr := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 4, label, true})
		c = append(c, 0, 0, 0, 0)
	}
	label := func(name string) { labels[name] = len(c) }

	// ---- 1. FrameLimiter hook (from 0x006B1B0C) ----
	limOff := uint32(len(c))
	emit("837c241400")                    // cmp dword ptr [esp+0x14], 0 (CLI fgFps)
	short("75", "lim_music")              // jne lim_music (honor explicit -fps: CLI override)
	emit("b8", le32(fpsLimitKey))         // mov eax, OptionFrameRateLimit
	near("e8", "get_opt")                 // call get_opt -> eax (or 0xFFFFFFFF)
	emit("83f8", []byte{fpsPresetCount})  // cmp eax, 8
	short("72", "lim_idx_ok")             // jb lim_idx_ok
	emit("b8", le32(fpsDefaultIdx))       // mov eax, 6 (240 FPS)
	label("lim_idx_ok")
	absAddr("8b0485", "fps_floats")       // mov eax, dword ptr [eax*4 + fps_floats]
	emit("a3", le32(fpsFgFloat))          // mov dword ptr [g_fgFpsFloat], eax
	// Fire queued music track once the 1s fade-out finishes, or replay live dynamic momentum/intensity
	// once Play_In_Game_Music_Default's built-in 10s Intro -> Neutral timer finishes.
	label("lim_music")
	emit("a1", le32(classicMusicPendingEvent))        // mov eax, dword ptr [pendingEvent]
	emit("85c0")                                      // test eax, eax
	short("74", "lim_done")                           // jz lim_done (idle fast path)
	emit("33c9")                                      // xor ecx, ecx
	emit("380d", le32(classicMusicInMatch))           // cmp byte ptr [classicMusicInMatch], cl
	short("74", "lim_clr_pend")                       // je lim_clr_pend (match ended)
	emit("ff15", le32(iatGetTickCount))               // call dword ptr [GetTickCount] -> eax
	emit("2b05", le32(classicMusicPendingTick))       // sub eax, dword ptr [pendingTick]
	short("78", "lim_done")                           // js lim_done (not due yet)
	emit("33c0" + "8705", le32(classicMusicPendingEvent)) // xor eax, eax; xchg eax, [pendingEvent] (atomically take & clear!)
	emit("83f801")                                    // cmp eax, 1 (sentinel: replay saved dynamic states)
	short("74", "lim_replay_dyn")                     // je lim_replay_dyn
	emit("50")                                        // push eax (save playEvent)
	near("e8", "post_music_bypass")                   // call post_music_bypass(eax)
	emit("58")                                        // pop eax
	emit("3d", le32(wwPlayDynamic))                   // cmp eax, Play_In_Game_Music_Default
	short("75", "lim_done")                           // jne lim_done
	// Classic -> Dynamic: schedule replay of live momentum + intensity right after 10s Intro -> Neutral
	emit("ff05", le32(classicMusicPendingEvent))      // inc dword ptr [pendingEvent] (0 -> 1)
	emit("ff15", le32(iatGetTickCount))               // call dword ptr [GetTickCount]
	emit("05", le32(10300))                           // add eax, 10300 (10.3s)
	emit("a3", le32(classicMusicPendingTick))         // mov dword ptr [pendingTick], eax
	short("eb", "lim_done")
	label("lim_replay_dyn")
	emit("a1", le32(classicMusicLastState))           // mov eax, [lastState]
	near("e8", "post_music_bypass")                   // call post_music_bypass (no-op if 0)
	emit("a1", le32(classicMusicLastIntensity))       // mov eax, [lastIntensity]
	near("e8", "post_music_bypass")                   // call post_music_bypass (no-op if 0)
	short("eb", "lim_done")
	label("lim_clr_pend")
	emit("890d", le32(classicMusicPendingEvent))      // mov dword ptr [pendingEvent], ecx (0)
	label("lim_done")
	c = append(c, fpsLimOrig...)          // movss xmm0, [0x011E2A20]
	to("e9", fpsLimResume)

	// ---- 2. OptionsUI_SaveSettings hook (from 0x004D66F6) ----
	// Runs right before GetConfigManager()->CommitOptions().
	saveOff := uint32(len(c))
	emit("b9", le32(fpsPendingDirty))                 // mov ecx, fpsPendingDirty
	emit("ba", le32(fpsLimitKey))                     // mov edx, OptionFrameRateLimit
	near("e8", "save_opt8")                           // call save_opt8
	emit("b9", le32(hudPendingDirty))                 // mov ecx, hudPendingDirty
	emit("ba", le32(hudScaleKey))                     // mov edx, OptionHudScale
	near("e8", "save_opt8")                           // call save_opt8

	emit("803d", le32(classicMusicPendingDirty), []byte{0}) // cmp byte ptr [classicMusicPendingDirty], 0
	short("74", "save_done")                                // je save_done
	emit("c605", le32(classicMusicPendingDirty), []byte{0}) // mov byte ptr [classicMusicPendingDirty], 0
	emit("0fb605", le32(classicMusicPendingVal))            // movzx eax, byte ptr [classicMusicPendingVal]
	emit("83f802")                                          // cmp eax, 2
	short("73", "save_done")                                // jae save_done
	emit("50")                                              // push eax (save newVal on stack)
	// Read previous OptionClassicMusic value before overwriting so we only swap live music if it changed.
	near("e8", "read_classic_opt")                          // call read_classic_opt -> eax = oldVal (0 or 1)
	emit("59")                                              // pop ecx (ecx = newVal)
	emit("50")                                              // push eax (save oldVal)
	emit("51")                                              // push ecx (save newVal)
	emit("51")                                              // push ecx (arg2 = newVal)
	emit("68", le32(classicMusicKey))                       // push OptionClassicMusic
	to("e8", setOptionFn)                                   // call SetOption (cdecl)
	emit("83c408")                                          // add esp, 8
	emit("59")                                              // pop ecx (newVal)
	emit("58")                                              // pop eax (oldVal)
	emit("3bc1")                                            // cmp eax, ecx
	short("74", "save_done")                                // je save_done (unchanged)
	emit("803d", le32(classicMusicInMatch), []byte{0})      // cmp byte ptr [classicMusicInMatch], 0
	short("74", "save_done")                                // je save_done (in menus, don't start match music)
	// Fade out the currently active soundtrack over 1000ms (1s) and queue the new soundtrack for +1000ms.
	emit("b8", le32(wwPlayDynamic))                         // mov eax, Play_In_Game_Music_Default
	emit("ba", le32(wwPlayProto))                           // mov edx, Play_Prototype_Music
	emit("85c9")                                            // test ecx, ecx
	short("75", "save_do_swap")                             // jnz save_do_swap (newVal == 1 -> stop Dynamic, queue Classic)
	emit("92")                                              // xchg eax, edx    (newVal == 0 -> stop Classic, queue Dynamic)
	label("save_do_swap")
	emit("8915", le32(classicMusicPendingEvent))            // mov dword ptr [pendingEvent], edx
	emit("6a04")                                            // push 4 (AkCurveInterpolation_Linear)
	emit("68", le32(1000))                                  // push 1000 (1s fade-out duration in ms)
	emit("6aff")                                            // push -1 (AK_INVALID_GAME_OBJECT -> all game objects)
	emit("6a00")                                            // push 0 (ActionOnEventType_Stop)
	emit("50")                                              // push stopEvent
	to("e8", wwiseExecAction)                               // call AK::SoundEngine::ExecuteActionOnEvent
	emit("83c414")                                          // add esp, 20
	emit("ff15", le32(iatGetTickCount))                     // call dword ptr [GetTickCount] -> eax
	emit("05", le32(1000))                                  // add eax, 1000
	emit("a3", le32(classicMusicPendingTick))               // mov dword ptr [pendingTick], eax

	label("save_done")
	to("e8", getConfigMgr) // displaced call GetConfigManager()
	to("e9", fpsSaveRes)

	// ---- 3. Global.ForceTranslateString hook (from 0x004B68A0) ----
	ftsOff := uint32(len(c))
	emit("85c0")                     // test eax, eax
	short("74", "fts_null")          // jz fts_null
	emit("80385e")                   // cmp byte ptr [eax], '^'
	short("75", "fts_normal")        // jne fts_normal
	emit("8138", le32(0x2147445E))   // cmp dword ptr [eax], "^DG!"
	short("75", "fts_normal")        // jne fts_normal
	emit("8a5004")                   // mov dl, byte ptr [eax+4]
	emit("80fa53")                   // cmp dl, 'S' ("^DG!SF0..7" / "^DG!SH0..7" / "^DG!SM0..1")
	short("74", "fts_stage")         // je fts_stage
	emit("80fa43")                   // cmp dl, 'C' ("^DG!CF" / "^DG!CH" / "^DG!CM")
	short("74", "fts_clear")         // je fts_clear
	emit("80fa4d")                   // cmp dl, 'M' ("^DG!Music")
	short("74", "fts_music")         // je fts_music
	emit("80fa46")                   // cmp dl, 'F' ("^DG!FpsLimit")
	short("74", "fts_fps")           // je fts_fps
	emit("80fa48")                   // cmp dl, 'H' ("^DG!HudScale")
	short("74", "fts_hud")           // je fts_hud
	label("fts_normal")
	to("e9", ftsResume)              // jmp 0x004B68A9
	label("fts_null")
	emit("b8", le32(ftsEmptyStr))    // mov eax, 0x011BA850 ("")
	short("eb", "fts_normal")

	// "^DG!Music": read live OptionClassicMusic (0 or 1, default 0)
	label("fts_music")
	near("e8", "read_classic_opt") // call read_classic_opt -> eax = 0 or 1
	near("e9", "fts_ret_digit")    // jmp fts_ret_digit

	// "^DG!FpsLimit" / "^DG!HudScale": read live index from ConfigManager::GetOption
	label("fts_fps")
	emit("6a", []byte{fpsDefaultIdx}) // push fpsDefaultIdx (6)
	emit("b8", le32(fpsLimitKey))     // mov eax, OptionFrameRateLimit
	short("eb", "fts_read")           // jmp fts_read
	label("fts_hud")
	emit("6a", []byte{hudDefaultIdx}) // push hudDefaultIdx (3)
	emit("b8", le32(hudScaleKey))     // mov eax, OptionHudScale
	label("fts_read")
	near("e8", "get_opt")                // call get_opt(eax) -> eax (or 0xFFFFFFFF)
	emit("59")                           // pop ecx (defaultIdx)
	emit("83f8", []byte{fpsPresetCount}) // cmp eax, 8
	short("72", "fts_ret_digit")         // jb fts_ret_digit
	emit("8bc1")                         // mov eax, ecx (defaultIdx)
	short("eb", "fts_ret_digit")

	// "^DG!CF" / "^DG!CH" / "^DG!CM": clear staged dirty flag
	label("fts_clear")
	emit("b9", le32(fpsLimitState)) // mov ecx, fpsLimitState
	emit("8a5005")                  // mov dl, byte ptr [eax+5]
	emit("80fa46")                  // cmp dl, 'F'
	short("75", "fts_clr_h")        // jne fts_clr_h
	emit("c60100")                  // mov byte ptr [ecx+0], 0 (fpsPendingDirty)
	short("eb", "fts_ret0")
	label("fts_clr_h")
	emit("80fa48")                  // cmp dl, 'H'
	short("75", "fts_clr_m")        // jne fts_clr_m
	emit("c6410200")                // mov byte ptr [ecx+2], 0 (hudPendingDirty)
	short("eb", "fts_ret0")
	label("fts_clr_m")
	emit("80fa4d")                  // cmp dl, 'M'
	short("75", "fts_normal")       // jne fts_normal
	emit("c6410400")                // mov byte ptr [ecx+4], 0 (classicMusicPendingDirty)
	label("fts_ret0")
	emit("33c0")                    // xor eax, eax ("0")
	short("eb", "fts_ret_digit")

	// "^DG!SF0..7" / "^DG!SH0..7" / "^DG!SM0..1": stage new value into writable .tls
	label("fts_stage")
	emit("8a4806")                       // mov cl, byte ptr [eax+6]
	emit("80e930")                       // sub cl, '0'
	emit("80f9", []byte{fpsPresetCount}) // cmp cl, 8
	short("73", "fts_normal")            // jae fts_normal
	emit("8a6805")                       // mov ch, byte ptr [eax+5]
	emit("ba", le32(fpsLimitState))      // mov edx, fpsLimitState
	emit("80fd46")                       // cmp ch, 'F'
	short("75", "fts_stg_h")             // jne fts_stg_h
	emit("884a01" + "c60201")            // mov [edx+1], cl; mov byte ptr [edx+0], 1
	short("eb", "fts_ret1")
	label("fts_stg_h")
	emit("80fd48")                       // cmp ch, 'H'
	short("75", "fts_stg_m")             // jne fts_stg_m
	emit("884a03" + "c6420201")          // mov [edx+3], cl; mov byte ptr [edx+2], 1
	short("eb", "fts_ret1")
	label("fts_stg_m")
	emit("80fd4d")                       // cmp ch, 'M'
	near("0f85", "fts_normal")           // jne fts_normal
	emit("80f902")                       // cmp cl, 2
	near("0f83", "fts_normal")           // jae fts_normal
	emit("884a05" + "c6420401")          // mov [edx+5], cl; mov byte ptr [edx+4], 1
	label("fts_ret1")
	emit("33c0" + "40")                  // xor eax, eax; inc eax ("1") -> falls through to fts_ret_digit!

	// Return L"0"..L"7" (eax = 0..7) directly into caller's GFxMovieView
	label("fts_ret_digit")
	emit("85f6")                     // test esi, esi
	short("74", "fts_abort")         // jz fts_abort
	emit("833e00")                   // cmp dword ptr [esi], 0
	short("74", "fts_abort")         // jz fts_abort
	absAddr("8d0485", "wide_digits") // lea eax, [eax*4 + wide_digits] -> L"0"..L"7"
	emit("895c2418")                 // mov [esp+0x18], ebx (pObjIface = NULL)
	emit("c744241c07000000")         // mov dword ptr [esp+0x1C], 7 (VT_StringW)
	emit("89442420")                 // mov [esp+0x20], eax (mValue.pStringW)
	emit("895c2424")                 // mov [esp+0x24], ebx
	emit("895c2428")                 // mov [esp+0x28], ebx
	emit("895c242c")                 // mov [esp+0x2C], ebx
	emit("8b0e" + "8b11")            // mov ecx, [esi] (GFxMovieView*); mov edx, [ecx]
	emit("8b9280000000")             // mov edx, [edx+0x80] (SetExternalInterfaceRetVal)
	emit("8d442418" + "50" + "ffd2") // lea eax, [esp+0x18]; push eax; call edx (thiscall, ret 4)
	label("fts_abort")
	to("e9", ftsRet) // jmp 0x004B69AE

	// ---- 4. Wwise_PostEvent hook (from 0x006BEAA0) ----
	// Entry (__cdecl): [esp+0] = retAddr, [esp+4] = AkGameObjectID, [esp+8] = AkUniqueID eventID.
	// When called via Audio_PostEventByID (0x00656D50), [esp+0] == 0x00656DA5 and [esp+0x1C] is its caller's retAddr.
	// eax, ecx, edx are scratch; ebx, esi, edi, ebp preserved.
	wwiseOff := uint32(len(c))
	emit("803d", le32(classicMusicBypass), []byte{0}) // cmp byte ptr [classicMusicBypass], 0
	short("75", "ww_orig")                            // jne ww_orig (bypass during live mid-match swap)
	emit("8b442408")                                  // mov eax, dword ptr [esp+8] (eventID)
	emit("3d", le32(wwPlayProto))                     // cmp eax, Play_Prototype_Music
	short("74", "ww_play_proto")
	emit("3d", le32(wwPlayDynamic))                   // cmp eax, Play_In_Game_Music_Default
	short("74", "ww_play_dyn")
	emit("3d", le32(wwStopDynamic))                   // cmp eax, Stop_In_Game_Music_Default
	short("74", "ww_stop_dyn")
	emit("3d", le32(wwStopProto))                     // cmp eax, Stop_Prototype_Music (server Music_Stop_Prototype)
	near("0f84", "ww_drop_if_classic")
	// Check the 7 dynamic momentum/intensity state events against compact table ww_state_ids
	// Entries 0..4 (ecx=7..3) are Set_Music_State_*; entries 5..6 (ecx=2..1) are Set_Music_Intensity_*.
	absAddr("ba", "ww_state_ids")                     // mov edx, ww_state_ids
	emit("6a07" + "59")                               // push 7; pop ecx
	label("ww_state_loop")
	emit("3b02")                                      // cmp eax, dword ptr [edx]
	near("0f84", "ww_state_record")                   // je ww_state_record
	emit("83c204")                                    // add edx, 4
	emit("49")                                        // dec ecx
	short("75", "ww_state_loop")                      // jne ww_state_loop
	// 99.99% fast path falls straight through to ww_orig!
	label("ww_orig")
	c = append(c, wwisePostOrig...)                   // xor eax, eax; cmp byte ptr [0x01979290], al
	to("e9", wwisePostResume)                         // jmp 0x006BEAA8

	label("ww_play_proto")
	// Entering match: set inMatch=1 and clear saved momentum/intensity from any prior match.
	emit("803d", le32(classicMusicInMatch), []byte{0})
	short("75", "ww_orig")                            // already in-match -> keep saved state
	emit("c605", le32(classicMusicInMatch), []byte{1})
	emit("33c0")                                      // xor eax, eax
	emit("a3", le32(classicMusicLastState))           // mov [lastState], 0
	emit("a3", le32(classicMusicLastIntensity))       // mov [lastIntensity], 0
	short("eb", "ww_orig")

	label("ww_play_dyn")
	// Already in-match (DungeonState/SpectatorState already started the soundtrack):
	// ALWAYS drop duplicate server Music_Start_Dynamic for both Dynamic and Classic (players & spectators)!
	emit("803d", le32(classicMusicInMatch), []byte{0})
	near("0f85", "ww_drop")                           // jne ww_drop
	near("e8", "read_classic_opt")                    // eax = 0 or 1
	emit("85c0")                                      // test eax, eax
	short("74", "ww_play_proto")                      // jz ww_play_proto (Dynamic: mark in-match and allow)
	emit("c7442408", le32(wwPlayProto))               // mov dword ptr [esp+8], Play_Prototype_Music
	short("eb", "ww_play_proto")                      // jmp ww_play_proto

	label("ww_stop_dyn")
	emit("c605", le32(classicMusicInMatch), []byte{0})
	near("e8", "read_classic_opt")                    // eax = 0 or 1
	emit("85c0")
	short("74", "ww_orig")
	emit("c7442408", le32(wwStopProto))               // mov dword ptr [esp+8], Stop_Prototype_Music
	short("eb", "ww_orig")

	label("ww_state_record")
	// Always record latest server momentum state (ecx > 2) or intensity (ecx <= 2) for Classic->Dynamic resume!
	emit("83f902")                                    // cmp ecx, 2
	short("76", "ww_rec_int")                         // jbe ww_rec_int
	emit("a3", le32(classicMusicLastState))           // mov [lastState], eax
	short("eb", "ww_drop_if_classic")
	label("ww_rec_int")
	emit("a3", le32(classicMusicLastIntensity))       // mov [lastIntensity], eax

	label("ww_drop_if_classic")
	// Drop server Music_Stop_Prototype & Set_Music_* during active 1s swap fade-out (>1) or when Classic ON!
	emit("833d", le32(classicMusicPendingEvent), []byte{1}) // cmp dword ptr [pendingEvent], 1
	short("77", "ww_drop")                                  // ja ww_drop (protect active 1s fade-out)
	near("e8", "read_classic_opt")
	emit("85c0")
	near("0f84", "ww_orig")                           // Dynamic ON -> allow!
	label("ww_drop")
	emit("33c0" + "c3")                               // xor eax, eax; ret (drop event cleanly)

	// ---- Helper: post_music_bypass(eax=eventID) ----
	label("post_music_bypass")
	emit("85c0")                                      // test eax, eax
	short("74", "pmb_ret")                            // jz pmb_ret
	emit("c605", le32(classicMusicBypass), []byte{1}) // mov byte ptr [classicMusicBypass], 1
	emit("6a00" + "50")                               // push 0; push eventID
	to("e8", audioPostByID)                           // call Audio_PostEventByID(eventID, 0)
	emit("83c408")                                    // add esp, 8
	emit("c605", le32(classicMusicBypass), []byte{0}) // mov byte ptr [classicMusicBypass], 0
	label("pmb_ret")
	emit("c3")                                        // ret

	// ---- Helper: save_opt8(ecx=dirtyAddr, edx=optionKey) ----
	label("save_opt8")
	emit("803900")                                    // cmp byte ptr [ecx], 0
	short("74", "so8_ret")                            // je so8_ret
	emit("c60100")                                    // mov byte ptr [ecx], 0
	emit("0fb64101")                                  // movzx eax, byte ptr [ecx+1]
	emit("83f8", []byte{fpsPresetCount})              // cmp eax, 8
	short("73", "so8_ret")                            // jae so8_ret
	emit("50" + "52")                                 // push eax (settingIdx); push edx (optionKey)
	to("e8", setOptionFn)                             // call SetOption (cdecl)
	emit("83c408")                                    // add esp, 8
	label("so8_ret")
	emit("c3")                                        // ret

	// ---- Helper: read_classic_opt() -> eax = 0 or 1 (preserves ebx, esi, edi, ebp) ----
	label("read_classic_opt")
	emit("b8", le32(classicMusicKey))                 // mov eax, OptionClassicMusic
	near("e8", "get_opt")                             // call get_opt(OptionClassicMusic) -> eax
	emit("83f801")                                    // cmp eax, 1
	short("74", "rco_ret")                            // je rco_ret (returns 1)
	emit("33c0")                                      // xor eax, eax (default 0)
	label("rco_ret")
	emit("c3")                                        // ret

	// ---- Helper: get_opt(eax=optionKey) -> eax = GetOption(key) or 0xFFFFFFFF ----
	label("get_opt")
	emit("50")                                        // push eax (optionKey)
	to("e8", getConfigMgr)                            // call GetConfigManager() -> eax
	emit("85c0")                                      // test eax, eax
	short("74", "go_fail")                            // jz go_fail
	emit("8bc8" + "8b11")                             // mov ecx, eax; mov edx, [ecx]
	emit("ff5234")                                    // call dword ptr [edx+0x34] (GetOption, thiscall, ret 4 pops key!)
	emit("c3")                                        // ret
	label("go_fail")
	emit("58" + "83c8ff" + "c3")                      // pop eax; or eax, -1; ret

	// ---- Aligned data tables ----
	for len(c)%4 != 0 {
		c = append(c, 0x90)
	}
	label("fps_floats")
	for _, f := range fpsPresetFloats {
		c = append(c, le32(math.Float32bits(f))...)
	}
	label("wide_digits")
	for d := byte('0'); d <= '7'; d++ {
		c = append(c, d, 0, 0, 0)
	}
	label("ww_state_ids")
	for _, id := range []uint32{wwStateLosing, wwStateDisadv, wwStateNeutral, wwStateAdv, wwStateWinning, wwIntLow, wwIntHigh} {
		c = append(c, le32(id)...)
	}

	for _, f := range fixups {
		if f.abs {
			binary.LittleEndian.PutUint32(c[f.at:], va+uint32(labels[f.label]))
			continue
		}
		rel := labels[f.label] - (f.at + f.size)
		if f.size == 1 {
			if rel < -128 || rel > 127 {
				panic("fpslimit: short jump to " + f.label + " out of range")
			}
			c[f.at] = byte(int8(rel))
		} else {
			binary.LittleEndian.PutUint32(c[f.at:], uint32(int32(rel)))
		}
	}
	if uint32(len(c)) > room {
		panic("fpslimit: cave exceeds .dgx room")
	}
	return fpsLimitLayout{code: c, limOff: limOff, saveOff: saveOff, ftsOff: ftsOff, wwiseOff: wwiseOff}
}

// fpsPacerCode builds the .dgx "fpspacer" piece: a high-precision QPC sub-millisecond
// frame pacer hooked at 0x006B1B23 -> 0x006B1B70.
func fpsPacerCode() []byte {
	va, room, _ := dgxPieceAt("fpspacer")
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
	short := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 1, label})
		c = append(c, 0)
	}
	near := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 4, label})
		c = append(c, 0, 0, 0, 0)
	}
	label := func(name string) { labels[name] = len(c) }

	emit("88d8")                                      // mov al, bl (0=fg, nonzero=bg)
	emit("5b")                                        // pop ebx (matches 0x006B1B52)
	emit("84c0")                                      // test al, al
	short("75", "pacer_bg")                           // jne pacer_bg
	emit("f30f1005", le32(fpsFgFloat))                // movss xmm0, [fpsFgFloat]
	short("eb", "pacer_got_fps")                      // jmp pacer_got_fps
	label("pacer_bg")
	emit("f30f1005", le32(fpsBgFloat))                // movss xmm0, [fpsBgFloat]
	label("pacer_got_fps")
	emit("f30f2cc8")                                  // cvttss2si ecx, xmm0 (targetFps)
	emit("85c9")                                      // test ecx, ecx
	near("0f8e", "pacer_exit_direct")                 // jle pacer_exit_direct (uncapped)

	emit("56" + "57")                                 // push esi; push edi
	emit("83ec10")                                    // sub esp, 16 ([esp+0..7]=now, [esp+8]=frameTicks, [esp+12]=sleepThresh)

	// Init cached QPF once
	emit("a1", le32(fpsQpfLo))                        // mov eax, [fpsQpfLo]
	emit("0b05", le32(fpsQpfHi))                      // or eax, [fpsQpfHi]
	short("75", "pacer_have_qpf")                     // jne pacer_have_qpf
	emit("51")                                        // push ecx (save targetFps)
	emit("68", le32(fpsQpfLo))                        // push &fpsQpf
	emit("ff15", le32(iatQPF))                        // call [QueryPerformanceFrequency]
	emit("59")                                        // pop ecx
	label("pacer_have_qpf")

	// frameTicks = qpf / targetFps; sleepThresh = qpf / 500 (~2ms)
	emit("a1", le32(fpsQpfLo))                        // mov eax, [fpsQpfLo]
	emit("8b15", le32(fpsQpfHi))                      // mov edx, [fpsQpfHi]
	emit("f7f1")                                      // div ecx
	emit("89442408")                                  // mov [esp+8], eax (frameTicks)
	emit("a1", le32(fpsQpfLo))                        // mov eax, [fpsQpfLo]
	emit("8b15", le32(fpsQpfHi))                      // mov edx, [fpsQpfHi]
	emit("b9", le32(500))                             // mov ecx, 500
	emit("f7f1")                                      // div ecx
	emit("8944240c")                                  // mov [esp+12], eax (sleepThresh)

	// QueryPerformanceCounter(&now)
	emit("54")                                        // push esp
	emit("ff15", le32(iatQPC))                        // call [QueryPerformanceCounter]

	// Load nextDeadline into edi:esi
	emit("8b35", le32(fpsNextLo))                     // mov esi, [fpsNextLo]
	emit("8b3d", le32(fpsNextHi))                     // mov edi, [fpsNextHi]
	emit("8bc6" + "0bc7")                             // mov eax, esi; or eax, edi
	short("74", "pacer_resync")                       // jz pacer_resync

	// rem = nextDeadline - now
	emit("8bc6" + "8bd7")                             // mov eax, esi; mov edx, edi
	emit("2b0424" + "1b542404")                       // sub eax, [esp]; sbb edx, [esp+4]
	short("78", "pacer_resync")                       // js pacer_resync (already past deadline)
	emit("85d2")                                      // test edx, edx
	short("75", "pacer_resync")                       // jnz pacer_resync (>4B ticks ahead)
	emit("8b4c2408" + "d1e1")                         // mov ecx, [esp+8]; shl ecx, 1 (2*frameTicks)
	emit("3bc1")                                      // cmp eax, ecx
	short("77", "pacer_resync")                       // ja pacer_resync (cap was just raised, don't stall!)

	// Wait loop: Sleep(1) while rem > 2ms, else pause spin-wait
	label("pacer_wait")
	emit("3b44240c")                                  // cmp eax, [esp+12]
	short("76", "pacer_spin")                         // jbe pacer_spin
	emit("6a01")                                      // push 1
	emit("ff15", le32(iatSleep))                      // call [Sleep]
	short("eb", "pacer_recheck")                      // jmp pacer_recheck
	label("pacer_spin")
	emit("f390")                                      // pause
	label("pacer_recheck")
	emit("54")                                        // push esp
	emit("ff15", le32(iatQPC))                        // call [QueryPerformanceCounter]
	emit("8bc6" + "8bd7")                             // mov eax, esi; mov edx, edi
	emit("2b0424" + "1b542404")                       // sub eax, [esp]; sbb edx, [esp+4]
	short("79", "pacer_wait")                         // jns pacer_wait (rem >= 0)

	// Advance nextDeadline += frameTicks; resync if still behind now
	emit("03742408" + "83d700")                       // add esi, [esp+8]; adc edi, 0
	emit("8bc6" + "8bd7")                             // mov eax, esi; mov edx, edi
	emit("2b0424" + "1b542404")                       // sub eax, [esp]; sbb edx, [esp+4]
	short("79", "pacer_store")                        // jns pacer_store

	label("pacer_resync")
	emit("8b3424" + "8b7c2404")                       // mov esi, [esp]; mov edi, [esp+4]
	emit("03742408" + "83d700")                       // add esi, [esp+8]; adc edi, 0

	label("pacer_store")
	emit("8935", le32(fpsNextLo))                     // mov [fpsNextLo], esi
	emit("893d", le32(fpsNextHi))                     // mov [fpsNextHi], edi
	emit("83c410" + "5f" + "5e")                      // add esp, 16; pop edi; pop esi
	label("pacer_exit_direct")
	to("e9", fpsPacerRet)                             // jmp 0x006B1B70 (pop ecx; ret)

	for _, f := range fixups {
		rel := labels[f.label] - (f.at + f.size)
		if f.size == 1 {
			if rel < -128 || rel > 127 {
				panic("fpspacer: short jump to " + f.label + " out of range")
			}
			c[f.at] = byte(int8(rel))
		} else {
			binary.LittleEndian.PutUint32(c[f.at:], uint32(int32(rel)))
		}
	}
	if uint32(len(c)) > room {
		panic("fpspacer: cave exceeds .dgx room")
	}
	return c
}

func fpsLimitCode() []byte {
	return buildFPSLimit().code
}

func fpsLimitSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("fpslimit")
	pacerVA, _, _ := dgxPieceAt("fpspacer")
	lay := buildFPSLimit()
	limJmp := append(append([]byte{0xE9}, le32((va+lay.limOff)-(fpsLimSite+5))...), 0x90, 0x90, 0x90)
	pacerJmp := append(append([]byte{0xE9}, le32(pacerVA-(fpsPacerSite+5))...), 0x90, 0x90, 0x90)
	saveJmp := append([]byte{0xE9}, le32((va+lay.saveOff)-(fpsSaveSite+5))...)
	ftsJmp := append(append([]byte{0xE9}, le32((va+lay.ftsOff)-(ftsSite+5))...), 0x90, 0x90, 0x90, 0x90)
	wwJmp := append(append([]byte{0xE9}, le32((va+lay.wwiseOff)-(wwisePostSite+5))...), 0x90, 0x90, 0x90)
	return []dragGrabSite{
		{fpsLimSite, fpsLimOrig, limJmp},
		{fpsPacerSite, fpsPacerOrig, pacerJmp},
		{fpsSaveSite, fpsSaveOrig, saveJmp},
		{ftsSite, ftsOrig, ftsJmp},
		{wwisePostSite, wwisePostOrig, wwJmp},
	}
}

// describeFPSLimit is Description["fpslimit"]: "on", "as-shipped" or "unknown".
func describeFPSLimit(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range fpsLimitSites() {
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
		va, _, _ := dgxPieceAt("fpslimit")
		code := fpsLimitCode()
		pva, _, _ := dgxPieceAt("fpspacer")
		pcode := fpsPacerCode()
		if got, err := img.bytesAt(va, len(code)); err == nil && bytes.Equal(got, code) {
			if pgot, perr := img.bytesAt(pva, len(pcode)); perr == nil && bytes.Equal(pgot, pcode) {
				return "on"
			}
		}
	}
	return "unknown"
}

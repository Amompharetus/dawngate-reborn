package exepatch

import (
	"bytes"
	"encoding/binary"
	"math"
)

// In-game Frame rate limit (OptionFrameRateLimit, FNV-1 = 0x96C4FFC0) and HUD Scale (OptionHudScale,
// FNV-1 = 0x8BCFBBED) options.
//
// Three hooks share the .dgx piece "fpslimit" and a 16-byte writable .tls staging block at 0x01C00110:
//  1. FrameLimiter (0x006B1B0C, 8 bytes): when no -fps: command-line flag overrides it, reads the live
//     OptionFrameRateLimit preset index (0..7) directly from ConfigManager::GetOption (single source of
//     truth shared with Preferences.prop and SetOption) and writes the matching float from fps_floats
//     {30, 60, 100, 120, 144, 165, 240, 360} into the live foreground FPS cap float [0x01978A78].
//     Background FPS [0x01978A74] stays 30.0f.
//  2. OptionsUI_SaveSettings (0x004D66F6, 5 bytes): right before ConfigManager::CommitOptions(), commits
//     any staged OptionFrameRateLimit / OptionHudScale index from .tls via SetOption (0x004D59D0), then
//     runs the displaced GetConfigManager() call so CommitOptions() writes Preferences.prop and ApplyOption
//     updates AppPrefs immediately.
//  3. Global.ForceTranslateString (0x004B68A0, 9 bytes): intercepts magic "^DG!..." commands from any
//     Scaleform movie (Options_GameSettings.gfx, Options_Graphics.gfx, UIRuntime.gfx) and returns an
//     unmanaged VT_StringW ("0".."7") directly into the caller's own GFxMovieView:
//       - "^DG!HudScale"  -> reads ConfigManager::GetOption(OptionHudScale), returns "0".."7" (default "3")
//       - "^DG!FpsLimit"  -> reads ConfigManager::GetOption(OptionFrameRateLimit), returns "0".."7" (default "6")
//       - "^DG!SF0".."7"  -> stages pending FPS limit index 0..7 in .tls, returns "1"
//       - "^DG!SH0".."7"  -> stages pending HUD scale index 0..7 in .tls, returns "1"
//       - "^DG!CF"        -> clears pending FPS limit dirty flag in .tls, returns "0"
//       - "^DG!CH"        -> clears pending HUD scale dirty flag in .tls, returns "0"
const (
	fpsLimitKey = 0x96C4FFC0 // FNV-1 of "optionframeratelimit"
	hudScaleKey = 0x8BCFBBED // FNV-1 of "optionhudscale"

	fpsLimitState     = 0x01C00110 // in .tls's slack after wardBushState (0x01C00100..0x01C0010F)
	fpsLimitStateRoom = 0x10
	fpsPendingDirty   = fpsLimitState + 0 // uint8: 1 when Options UI staged a new FPS limit index
	fpsPendingIdx     = fpsLimitState + 1 // uint8: staged FPS preset index (0..7)
	hudPendingDirty   = fpsLimitState + 2 // uint8: 1 when Options UI staged a new HUD scale index
	hudPendingIdx     = fpsLimitState + 3 // uint8: staged HUD preset index (0..7)

	fpsLimSite   = 0x006B1B0C // movss xmm0, [0x011E2A20] (8 bytes)
	fpsLimResume = 0x006B1B14
	fpsFgFloat   = 0x01978A78 // live foreground FPS cap float in FrameLimiter

	fpsSaveSite = 0x004D66F6 // call 0x00A6F930 before CommitOptions in OptionsUI_SaveSettings (5 bytes)
	fpsSaveRes  = 0x004D66FB

	ftsSite     = 0x004B68A0 // cmp eax, ebx; jne +5; mov eax, 0x11ba850 in Global.ForceTranslateString (9 bytes)
	ftsResume   = 0x004B68A9 // push eax
	ftsRet      = 0x004B69AE // clean SEH/frame epilogue in Global.ForceTranslateString
	ftsEmptyStr = 0x011BA850 // "" fallback when args[0] string ptr is NULL

	getConfigMgr = 0x00A6F930 // cdecl: ConfigManager* GetConfigManager()
	setOptionFn  = 0x004D59D0 // cdecl: SetOption(uint32 optionId, uint32 settingIdx)

	fpsDefaultIdx  = 6 // index 6 = 240 FPS in {30, 60, 100, 120, 144, 165, 240, 360}
	hudDefaultIdx  = 3 // index 3 = 100% in {75, 80, 90, 100, 110, 125, 140, 150}%
	fpsPresetCount = 8
)

var (
	fpsLimOrig  = mustHex("f30f1005202a1e01")   // movss xmm0, dword ptr [0x011E2A20]
	fpsSaveOrig = mustHex("e835925900")         // call 0x00A6F930 from 0x004D66F6
	ftsOrig     = mustHex("3bc37505b850a81b01") // cmp eax,ebx; jne +5; mov eax,0x011BA850

	fpsPresetFloats = [fpsPresetCount]float32{30, 60, 100, 120, 144, 165, 240, 360}
)

type fpsLimitLayout struct {
	code    []byte
	limOff  uint32
	saveOff uint32
	ftsOff  uint32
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
	// At entry: [esp+0x10] = float dt, [esp+0x14] = int fgFps (CLI -fps:), bl = isBackground (callee-saved).
	// eax, ecx, edx are dead after 0x006B1B0C.
	limOff := uint32(len(c))
	emit("837c241400")                    // cmp dword ptr [esp+0x14], 0 (CLI fgFps)
	short("75", "lim_done")               // jne lim_done (honor explicit -fps: CLI override)
	to("e8", getConfigMgr)                // call GetConfigManager() -> eax
	emit("85c0")                          // test eax, eax
	short("74", "lim_default")            // jz lim_default
	emit("8bc8" + "8b11")                 // mov ecx, eax; mov edx, [ecx]
	emit("68", le32(fpsLimitKey))         // push OptionFrameRateLimit
	emit("ff5234")                        // call dword ptr [edx+0x34] (GetOption, thiscall, ret 4) -> eax
	emit("83f8", []byte{fpsPresetCount})  // cmp eax, 8
	short("72", "lim_idx_ok")             // jb lim_idx_ok
	label("lim_default")
	emit("b8", le32(fpsDefaultIdx))       // mov eax, 6 (240 FPS)
	label("lim_idx_ok")
	absAddr("8b0485", "fps_floats")       // mov eax, dword ptr [eax*4 + fps_floats]
	emit("a3", le32(fpsFgFloat))          // mov dword ptr [g_fgFpsFloat], eax
	label("lim_done")
	c = append(c, fpsLimOrig...)          // movss xmm0, [0x011E2A20]
	to("e9", fpsLimResume)

	// ---- 2. OptionsUI_SaveSettings hook (from 0x004D66F6) ----
	// Runs right before GetConfigManager()->CommitOptions(). SetOption (0x004D59D0) is cdecl and
	// preserves ebx, esi, edi, ebp.
	saveOff := uint32(len(c))
	emit("803d", le32(fpsPendingDirty), []byte{0}) // cmp byte ptr [fpsPendingDirty], 0
	short("74", "save_check_hud")                  // je save_check_hud
	emit("c605", le32(fpsPendingDirty), []byte{0}) // mov byte ptr [fpsPendingDirty], 0
	emit("0fb605", le32(fpsPendingIdx))            // movzx eax, byte ptr [fpsPendingIdx]
	emit("83f8", []byte{fpsPresetCount})           // cmp eax, 8
	short("73", "save_check_hud")                  // jae save_check_hud
	emit("50")                                     // push eax (settingIdx)
	emit("68", le32(fpsLimitKey))                  // push OptionFrameRateLimit
	to("e8", setOptionFn)                          // call SetOption (cdecl)
	emit("83c408")                                 // add esp, 8
	label("save_check_hud")
	emit("803d", le32(hudPendingDirty), []byte{0}) // cmp byte ptr [hudPendingDirty], 0
	short("74", "save_done")                       // je save_done
	emit("c605", le32(hudPendingDirty), []byte{0}) // mov byte ptr [hudPendingDirty], 0
	emit("0fb605", le32(hudPendingIdx))            // movzx eax, byte ptr [hudPendingIdx]
	emit("83f8", []byte{fpsPresetCount})           // cmp eax, 8
	short("73", "save_done")                       // jae save_done
	emit("50")                                     // push eax (settingIdx)
	emit("68", le32(hudScaleKey))                  // push OptionHudScale
	to("e8", setOptionFn)                          // call SetOption (cdecl)
	emit("83c408")                                 // add esp, 8
	label("save_done")
	to("e8", getConfigMgr) // displaced call GetConfigManager()
	to("e9", fpsSaveRes)

	// ---- 3. Global.ForceTranslateString hook (from 0x004B68A0) ----
	// At entry: eax = args[0] C-string (or NULL), ebx = 0, esi = [esp+0x168] (*esi = caller's GFxMovieView*).
	// [esp+0x18..0x2F] is free 24-byte GFxValue scratch (identical slot used by 0x004B693F).
	// No local C++ objects are constructed yet (SEH state == -1), so returning early jumps cleanly to 0x004B69AE.
	ftsOff := uint32(len(c))
	emit("85c0")                     // test eax, eax
	near("0f84", "fts_null")         // jz fts_null
	emit("80385e")                   // cmp byte ptr [eax], '^'
	near("0f85", "fts_normal")       // jne fts_normal
	emit("80780144")                 // cmp byte ptr [eax+1], 'D'
	near("0f85", "fts_normal")       // jne fts_normal
	emit("80780247")                 // cmp byte ptr [eax+2], 'G'
	near("0f85", "fts_normal")       // jne fts_normal
	emit("80780321")                 // cmp byte ptr [eax+3], '!'
	near("0f85", "fts_normal")       // jne fts_normal
	emit("8a5004")                   // mov dl, byte ptr [eax+4]
	emit("80fa48")                   // cmp dl, 'H' ("^DG!HudScale")
	near("0f84", "fts_hud")          // je fts_hud
	emit("80fa46")                   // cmp dl, 'F' ("^DG!FpsLimit")
	near("0f84", "fts_fps")          // je fts_fps
	emit("80fa53")                   // cmp dl, 'S' ("^DG!SF0..7" / "^DG!SH0..7")
	short("74", "fts_stage")         // je fts_stage
	emit("80fa43")                   // cmp dl, 'C' ("^DG!CF" / "^DG!CH")
	near("0f85", "fts_normal")       // jne fts_normal

	// "^DG!CF" / "^DG!CH": clear staged dirty flag
	emit("8a5005")                                 // mov dl, byte ptr [eax+5]
	emit("80fa46")                                 // cmp dl, 'F'
	short("75", "fts_clr_h")                       // jne fts_clr_h
	emit("c605", le32(fpsPendingDirty), []byte{0}) // mov byte ptr [fpsPendingDirty], 0
	emit("33c0")                                   // xor eax, eax ("0")
	near("e9", "fts_ret_digit")                    // jmp fts_ret_digit
	label("fts_clr_h")
	emit("80fa48")                                 // cmp dl, 'H'
	near("0f85", "fts_normal")                     // jne fts_normal
	emit("c605", le32(hudPendingDirty), []byte{0}) // mov byte ptr [hudPendingDirty], 0
	emit("33c0")                                   // xor eax, eax ("0")
	near("e9", "fts_ret_digit")                    // jmp fts_ret_digit

	// "^DG!SF0..7" / "^DG!SH0..7": stage new index into writable .tls
	label("fts_stage")
	emit("8a4806")                                 // mov cl, byte ptr [eax+6]
	emit("80e930")                                 // sub cl, '0'
	emit("80f9", []byte{fpsPresetCount})           // cmp cl, 8
	near("0f83", "fts_normal")                     // jae fts_normal
	emit("8a5005")                                 // mov dl, byte ptr [eax+5]
	emit("80fa46")                                 // cmp dl, 'F'
	short("75", "fts_stg_h")                       // jne fts_stg_h
	emit("880d", le32(fpsPendingIdx))              // mov byte ptr [fpsPendingIdx], cl
	emit("c605", le32(fpsPendingDirty), []byte{1}) // mov byte ptr [fpsPendingDirty], 1
	emit("b801000000")                             // mov eax, 1 ("1")
	near("e9", "fts_ret_digit")                    // jmp fts_ret_digit
	label("fts_stg_h")
	emit("80fa48")                                 // cmp dl, 'H'
	near("0f85", "fts_normal")                     // jne fts_normal
	emit("880d", le32(hudPendingIdx))              // mov byte ptr [hudPendingIdx], cl
	emit("c605", le32(hudPendingDirty), []byte{1}) // mov byte ptr [hudPendingDirty], 1
	emit("b801000000")                             // mov eax, 1 ("1")
	near("e9", "fts_ret_digit")                    // jmp fts_ret_digit

	// "^DG!FpsLimit" / "^DG!HudScale": read live index from ConfigManager::GetOption
	label("fts_fps")
	emit("6a", []byte{fpsDefaultIdx}) // push fpsDefaultIdx (6)
	emit("68", le32(fpsLimitKey))     // push OptionFrameRateLimit
	short("eb", "fts_read")           // jmp fts_read
	label("fts_hud")
	emit("6a", []byte{hudDefaultIdx}) // push hudDefaultIdx (3)
	emit("68", le32(hudScaleKey))     // push OptionHudScale
	label("fts_read")
	to("e8", getConfigMgr)               // call GetConfigManager() -> eax (preserves ebx=0, esi)
	emit("85c0")                         // test eax, eax
	short("74", "fts_use_def")           // jz fts_use_def
	emit("8bc8" + "8b11")                // mov ecx, eax; mov edx, [ecx]
	emit("ff3424")                       // push dword ptr [esp] (option key)
	emit("ff5234")                       // call dword ptr [edx+0x34] (GetOption, thiscall, ret 4) -> eax
	emit("83f8", []byte{fpsPresetCount}) // cmp eax, 8
	short("72", "fts_idx_ok")            // jb fts_idx_ok
	label("fts_use_def")
	emit("8b442404") // mov eax, [esp+4] (defaultIdx)
	label("fts_idx_ok")
	emit("83c408") // add esp, 8 (restore entry esp)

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
	label("fts_null")
	emit("b8", le32(ftsEmptyStr)) // mov eax, 0x011BA850 ("")
	label("fts_normal")
	to("e9", ftsResume) // jmp 0x004B68A9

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
	return fpsLimitLayout{code: c, limOff: limOff, saveOff: saveOff, ftsOff: ftsOff}
}

func fpsLimitCode() []byte {
	return buildFPSLimit().code
}

func fpsLimitSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("fpslimit")
	lay := buildFPSLimit()
	limJmp := append(append([]byte{0xE9}, le32((va+lay.limOff)-(fpsLimSite+5))...), 0x90, 0x90, 0x90)
	saveJmp := append([]byte{0xE9}, le32((va+lay.saveOff)-(fpsSaveSite+5))...)
	ftsJmp := append(append([]byte{0xE9}, le32((va+lay.ftsOff)-(ftsSite+5))...), 0x90, 0x90, 0x90, 0x90)
	return []dragGrabSite{
		{fpsLimSite, fpsLimOrig, limJmp},
		{fpsSaveSite, fpsSaveOrig, saveJmp},
		{ftsSite, ftsOrig, ftsJmp},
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
		if got, err := img.bytesAt(va, len(code)); err == nil && bytes.Equal(got, code) {
			return "on"
		}
	}
	return "unknown"
}

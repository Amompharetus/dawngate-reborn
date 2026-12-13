package exepatch

import "bytes"

// Pause grey screen (PausedFX / pausedQuad) and AFK-kick immunity while paused.
//
// 1. SetPaused (0x006A3EA0), called when the client receives kGmsPauseMsgs {0xCD, 0x01, paused} (0x006B6520),
//    calls SetSimTimePaused (0x008F9AE0) at 0x006A3EBE, which freezes simulation time/animations/audio, but never
//    called SetPausedFX (0x0055FEA0) — only GameTipsUI did. Hooking 0x006A3EBE into .dgx's pausefx piece runs
//    SetSimTimePaused and then toggles SetPausedFX(paused) so the game's built-in pausedQuad greyscale post-FX
//    activates automatically on pause and clears on resume.
// 2. The client's AFK check (0x0066C72A, only reached in state 5 / in-game when the 4-minute warning timer fires)
//    measures wall-clock time without checking IsPaused. Hooking 0x0066C72A checks IsPaused(clientSim); while
//    paused it calls ResetAFKTimers (0x0066C1D0) and skips the AFK warning/disconnect so players are never kicked
//    during a long (up to 30-minute) pause.
const (
	pauseSetPausedSite = 0x006A3EBE // call 0x008F9AE0 (5 bytes) inside SetPaused (0x006A3EA0)
	pauseSetSimPaused  = 0x008F9AE0 // SetSimTimePaused(void* sim, bool paused) __cdecl
	pauseSetPausedFX   = 0x0055FEA0 // Graphics_SetPausedFX(bool paused) __cdecl
	pauseGraphicsPtr   = 0x0159A038 // GameGraphics*
	pauseClockPtr      = 0x01BCC5E0 // timer global read by SetPausedFX when paused != 0
	pauseGetSim        = 0x008EF090 // GetGameSimulator() __cdecl
	pauseSimIsPaused   = 0x008EF070 // GameSimulator_IsPaused(void* sim) __cdecl (authoritative kGmsPauseMsgs flag)

	pauseAfkSite       = 0x0066C72A // mov ecx, dword ptr [eax+0x6128] (6 bytes) inside in-game AFK check
	pauseAfkResume     = 0x0066C730 // next instruction after pauseAfkSite
	pauseAfkSkip       = 0x0066C790 // end of AFK check block
	pauseAppPtr        = 0x019768C0 // GameApp* (+0x08 = clientSim)
	pauseIsSimPaused   = 0x008F9B80 // IsPaused(void* sim) __cdecl
	pauseResetAFK      = 0x0066C1D0 // ResetAFKTimers() __cdecl

	pauseAfkOffset = 0x60 // offset of the AFK hook cave inside .dgx's pausefx piece
)

var (
	pauseSetPausedOrig = mustHex("e81d5c2500")   // call 0x008F9AE0
	pauseAfkOrig       = mustHex("8b8828610000") // mov ecx, [eax+0x6128]
)

// pauseFXCode builds .dgx's pausefx piece: SetPausedFX hook at +0x00, AFK pause guard at +pauseAfkOffset.
func pauseFXCode() []byte {
	va, _, _ := dgxPieceAt("pausefx")
	var c []byte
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

	// +0x00: pausefx_setpaused(void* clientSim, uint32 paused) __cdecl
	emit("ff742408")            // push dword ptr [esp+8]  ; paused
	emit("ff742408")            // push dword ptr [esp+8]  ; clientSim
	to("e8", pauseSetSimPaused) // call SetSimTimePaused
	emit("83c408")              // add esp, 8
	emit("833d", le32(pauseGraphicsPtr), []byte{0}) // cmp dword ptr [GameGraphics], 0
	emit("74")
	j1 := len(c)
	c = append(c, 0)
	emit("833d", le32(pauseClockPtr), []byte{0}) // cmp dword ptr [ClockGlobal], 0
	emit("74")
	j2 := len(c)
	c = append(c, 0)
	emit("0fb6442408") // movzx eax, byte ptr [esp+8] ; requested paused
	emit("85c0")       // test eax, eax
	emit("75")         // jne apply_fx (pausing -> always turn FX on)
	jApply := len(c)
	c = append(c, 0)
	// Unpausing: if authoritative server match pause (kGmsPauseMsgs) is still active (e.g. SpectatorState
	// speed keys 1..8 calling SetPaused(0)), keep SetPausedFX(1) active so spectator matches in-game pause.
	to("e8", pauseGetSim) // call GetGameSimulator()
	emit("85c0")          // test eax, eax
	emit("74")            // jz apply_fx (eax=0)
	jNoSim := len(c)
	c = append(c, 0)
	emit("50")                 // push eax
	to("e8", pauseSimIsPaused) // call GameSimulator_IsPaused(sim) -> al
	emit("83c404")             // add esp, 4
	emit("0fb6c0")             // movzx eax, al
	applyOff := len(c)
	c[jApply] = byte(applyOff - (jApply + 1))
	c[jNoSim] = byte(applyOff - (jNoSim + 1))
	emit("50")                 // push eax
	to("e8", pauseSetPausedFX) // call SetPausedFX
	emit("83c404")             // add esp, 4
	done := len(c)
	c[j1] = byte(done - (j1 + 1))
	c[j2] = byte(done - (j2 + 1))
	emit("c3") // ret

	if len(c) > pauseAfkOffset {
		panic("pausefx: setpaused cave runs into AFK cave")
	}
	c = append(c, make([]byte, pauseAfkOffset-len(c))...)

	// +0x40: pausefx_afk — entered from 0x0066C72A with eax = [0x019768C0] != NULL and game state == 5
	emit("8b4808") // mov ecx, dword ptr [eax+8] ; clientSim
	emit("85c9")   // test ecx, ecx
	emit("74")
	j3 := len(c)
	c = append(c, 0)
	emit("51")                 // push ecx
	to("e8", pauseIsSimPaused) // call IsPaused(clientSim)
	emit("83c404")             // add esp, 4
	emit("84c0")               // test al, al
	emit("74")
	j4 := len(c)
	c = append(c, 0)
	to("e8", pauseResetAFK) // call ResetAFKTimers()
	to("e9", pauseAfkSkip)  // jmp 0x0066C790 (skip AFK warning/disconnect)
	notPaused := len(c)
	c[j3] = byte(notPaused - (j3 + 1))
	c[j4] = byte(notPaused - (j4 + 1))
	emit("a1", le32(pauseAppPtr)) // mov eax, dword ptr [0x019768C0]
	c = append(c, pauseAfkOrig...)
	to("e9", pauseAfkResume) // jmp 0x0066C730
	return c
}

func pauseFXSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("pausefx")
	setCall := append([]byte{0xE8}, le32(va-(pauseSetPausedSite+5))...)
	afkJmp := append(append([]byte{0xE9}, le32((va+pauseAfkOffset)-(pauseAfkSite+5))...), 0x90)
	return []dragGrabSite{
		{pauseSetPausedSite, pauseSetPausedOrig, setCall},
		{pauseAfkSite, pauseAfkOrig, afkJmp},
	}
}

// describePauseFX is Description["pausefx"]: "on", "as-shipped" or "unknown".
func describePauseFX(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range pauseFXSites() {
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
		va, _, _ := dgxPieceAt("pausefx")
		want := pauseFXCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

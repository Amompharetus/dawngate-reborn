package exepatch

import "bytes"

// Spectator fallback for Global.GetAbilityDescription (0x004B12B0) so Parasite and jungle camp
// timers (modifier_DG_ParasiteTimer, modifier_DG_CampTimer1..11) display automatically in
// Spectator mode without requiring the spectator to click/select a shaper first.
//
// In Global.GetAbilityDescription (0x004B12B0):
//   0x004B13C6: push 1
//   0x004B13CA: call 0x0066CDA0   ; GetLocalPlayerShaper(1) -> NULL for spectators with no selection
//   0x004B13CF: mov  esi, eax
//   ...
//   0x004B1411: cmp  esi, ebx     ; if NULL -> returns empty string!
//
// Hooking 0x004B13CA into .dgx's spectimers piece calls GetLocalPlayerShaper(1) first; if non-NULL
// it returns immediately (zero change for players or spectators with a selected shaper). If NULL,
// it scans player slots 0..9 on clientSim (GameApp+0x08) via GetPlayerBySlot (0x008F0D90) and
// GetPlayerShaper (0x00911340) and returns the first valid shaper (all 10 shapers carry the
// replicated Parasite and jungle camp timer modifiers).
const (
	specTimersCallSite      = 0x004B13CA // call 0x0066CDA0 (5 bytes) inside Global.GetAbilityDescription
	specTimersGetLocalFn    = 0x0066CDA0 // GetLocalPlayerShaper(int allowSpecTarget) __cdecl
	specTimersGetBySlotFn   = 0x008F0D90 // GetPlayerBySlot(void* sim, int slot) __cdecl
	specTimersGetShaperFn   = 0x00911340 // GetPlayerShaper(void* player) __cdecl
	specTimersGameAppPtr    = 0x019768C0 // GameApp* (+0x08 = clientSim)
)

var specTimersCallOrig = mustHex("e8d1b91b00") // call 0x0066CDA0

func specTimersCode() []byte {
	va, room, _ := dgxPieceAt("spectimers")
	var c []byte
	emit := func(h string) {
		c = append(c, mustHex(h)...)
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}

	// First try stock GetLocalPlayerShaper([esp+4])
	emit("ff742404")                // push dword ptr [esp+4]
	to("e8", specTimersGetLocalFn)  // call 0x0066CDA0
	emit("83c404")                  // add  esp, 4
	emit("85c0")                    // test eax, eax
	emit("75")                      // jne  ret_ok
	jOk := len(c)
	c = append(c, 0)

	// Spectator fallback: scan slots 0..9 on clientSim for first valid shaper
	emit("53") // push ebx
	emit("56") // push esi
	emit("8b35")
	c = append(c, le32(specTimersGameAppPtr)...) // mov esi, [GameApp]
	emit("85f6")                                 // test esi, esi
	emit("74")                                   // jz fail
	jFail1 := len(c)
	c = append(c, 0)
	emit("8b7608") // mov esi, [esi+8] (clientSim)
	emit("85f6")   // test esi, esi
	emit("74")     // jz fail
	jFail2 := len(c)
	c = append(c, 0)
	emit("33db") // xor ebx, ebx (slot = 0)

	loopOff := len(c)
	emit("53")                       // push ebx (slot)
	emit("56")                       // push esi (clientSim)
	to("e8", specTimersGetBySlotFn)  // call GetPlayerBySlot
	emit("83c408")                   // add  esp, 8
	emit("85c0")                     // test eax, eax
	emit("74")                       // jz next_slot
	jNext := len(c)
	c = append(c, 0)
	emit("50")                       // push eax (player)
	to("e8", specTimersGetShaperFn)  // call GetPlayerShaper
	emit("83c404")                   // add  esp, 4
	emit("85c0")                     // test eax, eax
	emit("75")                       // jne done_pop
	jFound := len(c)
	c = append(c, 0)

	nextOff := len(c)
	c[jNext] = byte(nextOff - (jNext + 1))
	emit("43")     // inc ebx
	emit("83fb0a") // cmp ebx, 10
	emit("7c")     // jl loop_slot
	c = append(c, byte(loopOff-(len(c)+1)))

	failOff := len(c)
	c[jFail1] = byte(failOff - (jFail1 + 1))
	c[jFail2] = byte(failOff - (jFail2 + 1))
	emit("33c0") // xor eax, eax

	popOff := len(c)
	c[jFound] = byte(popOff - (jFound + 1))
	emit("5e") // pop esi
	emit("5b") // pop ebx

	retOff := len(c)
	c[jOk] = byte(retOff - (jOk + 1))
	emit("c3") // ret

	if uint32(len(c)) > room {
		panic("spectimers: cave exceeds .dgx room")
	}
	return c
}

func specTimersSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("spectimers")
	call := append([]byte{0xE8}, le32(va-(specTimersCallSite+5))...)
	return []dragGrabSite{
		{specTimersCallSite, specTimersCallOrig, call},
	}
}

// describeSpecTimers is Description["spectimers"]: "on", "as-shipped" or "unknown".
func describeSpecTimers(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range specTimersSites() {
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
		va, _, _ := dgxPieceAt("spectimers")
		want := specTimersCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

package exepatch

import "bytes"

// Fix enemy Shapers staying visible and walking in place in Fog of War when an ignoreFrustumCheck
// effect (floating combat text gold/XP/damage/heal, Freia W, Rezen Q/E, Netherbind, stuns, etc.)
// is attached to them as they enter fog or fade out.
//
// Root cause in Dawngate.exe:
//   1) GameGraphics::Update (0x00579DA0..0x00579EBC) hides objects that dropped out of the visible
//      list since the previous frame (setting gfxObj->bVisible [edi+8] = 0 at 0x00579EA7). Before
//      hiding, 0x00579DD9..0x00579E2F checks noun->ignoreFrustumChecks ([noun+0x328]) and attached
//      kGfx_Effect->ignoreFrustumCheck ([effect+0x90]) to keep off-screen objects updating via
//      graphicsObjectForceUpdateList (0x00579E7A). That check NEVER verifies whether the object was
//      dropped due to Fog of War (kCF_Disabled / kCF_SpectatorDisabled) or FadeStep opacity == 0,
//      so any of the 89 ServerEventDefs with ignoreFrustumCheck=true (including every gold/XP/damage
//      combat-text popup!) re-adds the fogged Shaper to the visible list with bVisible still 1.
//   2) GameClient_OnGmsObjectEnterFoW (0x006B84D1 -> Locomotion_Stop 0x00890240) freezes position
//      and stops locomotion goals, but never zeroes cGameObject::mVelocity ([esi+0x30..0x38]).
//      While graphicsObjectForceUpdateList keeps ticking the model, 0x0057BBE0 reads the stale
//      non-zero mVelocity and loops the walk animation in place at the frozen spot.
//
// Fix:
//   1) Hook 0x00579DD9 into fowhide_gfx: compute nounData identically, then if the object is fogged
//      (kCF_SpectatorDisabled, or kCF_Disabled with fowControlsObjectVisibility != 0) or FadeStep
//      faded it to 0 ('FADE' && opacity == 0), jump straight to 0x00579EA7 (bVisible = 0 & hide).
//      Visible objects leaving the camera frustum continue to 0x00579DE7 unchanged.
//   2) Hook 0x006B84D1 (`call 0x00890240`) into fowhide_vel: zero mVelocity ([esi+0x30..0x38]) and
//      tail-jump to 0x00890240 (Locomotion_Stop).
const (
	fowHideGfxSite   = 0x00579DD9 // 14 bytes: load nounData before ignoreFrustumChecks test
	fowHideGfxNormal = 0x00579DE7 // normal off-screen frustum check continuation
	fowHideGfxHide   = 0x00579EA7 // hide path: mov byte ptr [edi+8], 0; call UpdateGfxObject
	fowHideVelSite   = 0x006B84D1 // 5 bytes: call 0x00890240 (Locomotion_Stop) in OnGmsObjectEnterFoW
	fowHideStopFn    = 0x00890240 // Locomotion_Stop(cGameObject*, 0, 0)
	fowHideVelOffset = 0x50       // offset of fowhide_vel entry within the fowhide piece
)

var (
	fowHideGfxOrig = mustHex("8b430485c074058b4068eb0233c0") // mov eax,[ebx+4]; test; je; mov eax,[eax+68]; jmp; xor eax,eax
	fowHideVelOrig = mustHex("e86a7d1d00")                   // call 0x00890240
)

func fowHideCode() []byte {
	va, room, _ := dgxPieceAt("fowhide")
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

	// fowhide_gfx (offset 0x00):
	// Entry: ebx = cGameObject*, edi = cGameObjectGraphics*
	emit("8b4304")               // 0x00: mov  eax, dword ptr [ebx + 4]
	emit("85c0")                 // 0x03: test eax, eax
	emit("7405")                 // 0x05: je   +5 (0x0c)
	emit("8b4068")               // 0x07: mov  eax, dword ptr [eax + 0x68]
	emit("eb02")                 // 0x0a: jmp  +2 (0x0e)
	emit("33c0")                 // 0x0c: xor  eax, eax
	emit("85c0")                 // 0x0e: test eax, eax
	emit("742a")                 // 0x10: je   .normal (0x3c)
	emit("f6435a08")             // 0x12: test byte ptr [ebx + 0x5a], 0x08 (kCF_SpectatorDisabled)
	emit("7529")                 // 0x16: jne  .hide (0x41)
	emit("f6435a01")             // 0x18: test byte ptr [ebx + 0x5a], 0x01 (kCF_Disabled)
	emit("7409")                 // 0x1c: je   .check_fade (0x27)
	emit("80b8cd02000000")       // 0x1e: cmp  byte ptr [eax + 0x2cd], 0   (fowControlsObjectVisibility)
	emit("751a")                 // 0x25: jne  .hide (0x41)
	// .check_fade (0x27):
	emit("81bb7008000046414445") // 0x27: cmp  dword ptr [ebx + 0x870], 'FADE'
	emit("7509")                 // 0x31: jne  .normal (0x3c)
	emit("83bb6808000000")       // 0x33: cmp  dword ptr [ebx + 0x868], 0   (fadeOpacity == 0.0f)
	emit("7405")                 // 0x3a: je   .hide (0x41)
	// .normal (0x3c):
	to("e9", fowHideGfxNormal)   // 0x3c: jmp  0x00579DE7
	// .hide (0x41):
	to("e9", fowHideGfxHide)     // 0x41: jmp  0x00579EA7

	if len(c) != 0x46 {
		panic("fowhide: unexpected fowhide_gfx size")
	}
	for len(c) < fowHideVelOffset {
		c = append(c, 0xCC)
	}

	// fowhide_vel (offset 0x50):
	// Entry from 0x006B84D1: esi = cGameObject*, stack = [ret, esi, 0, 0]
	emit("33c0")                 // 0x50: xor  eax, eax
	emit("894630")               // 0x52: mov  dword ptr [esi + 0x30], eax (mVelocity.x = 0)
	emit("894634")               // 0x55: mov  dword ptr [esi + 0x34], eax (mVelocity.y = 0)
	emit("894638")               // 0x58: mov  dword ptr [esi + 0x38], eax (mVelocity.z = 0)
	to("e9", fowHideStopFn)      // 0x5b: jmp  0x00890240 (Locomotion_Stop)

	if uint32(len(c)) > room {
		panic("fowhide: cave exceeds .dgx room")
	}
	return c
}

func fowHideSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("fowhide")
	gfxJmp := append([]byte{0xE9}, le32(va-(fowHideGfxSite+5))...)
	gfxJmp = append(gfxJmp, bytes.Repeat([]byte{0x90}, len(fowHideGfxOrig)-len(gfxJmp))...)
	velCall := append([]byte{0xE8}, le32((va+fowHideVelOffset)-(fowHideVelSite+5))...)
	return []dragGrabSite{
		{fowHideGfxSite, fowHideGfxOrig, gfxJmp},
		{fowHideVelSite, fowHideVelOrig, velCall},
	}
}

// describeFowHide is Description["fowhide"]: "on", "as-shipped" or "unknown".
func describeFowHide(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range fowHideSites() {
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
		va, _, _ := dgxPieceAt("fowhide")
		want := fowHideCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

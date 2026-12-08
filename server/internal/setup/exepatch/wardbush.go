package exepatch

import "bytes"

// League-style green targeting cursor when hovering a Ward over grass/brush.
//
// In Dawngate.exe (build 854):
//   - Ability reticle update (0x00567A60) positions the cursor-following placement circle ([edi+0x2575C]) at the
//     clamped cursor world coordinates (x, y) via ReticleRenderer::SetPosition (0x006450D0) and then sets its
//     radius via ReticleRenderer::SetCircleRadius (0x00645130) at 0x0056870C.
//   - Active targeting ability slot is stored at 0x01977FB8 (enum: 1 = ward).
//   - The loaded level's GrassMap (SM_Map_v5_GrassMap.tga / MM_Map_v3_GrassMap.tga) lives inside cLineOfSight,
//     retrieved on the main thread via GetGameSim (0x008EF090) -> GetLoS (0x008EF510), and queried for any world
//     (x, y) via cLineOfSight::IsPositionInGrass (0x009185E0, __thiscall, takes const float pos[2]*). Since
//     CpReticle stores (float x, float y) at offsets +0x00 and +0x04, pReticle itself is passed directly.
//   - GameplayControls::UpdateCursor (0x00697B80) selects the hardware targeting cursor via
//     cSPUICursorManager::SetActiveCursor (0x00AF1D20): 0x138C (orange target_default), 0x138D (blue
//     target_friendly), 0x138E (red target_enemy).
//
// Two-site hook into .dgx's wardbush piece with 8 bytes of writable state in .tls's slack:
//   1. Site 1 (0x0056870C, main Update thread): checks if active slot == 1 (Ward) and IsPositionInGrass(pReticle),
//      storing 1 or 0 in wardInGrass (0x01C00100), then tail-calls the original 0x00645130.
//   2. Site 2 (0x00AF1D20, cSPUICursorManager::SetActiveCursor): when active slot == 1, wardInGrass != 0, and
//      cursorId is 0x138C..0x138E, lazy-loads cursor ID 0x1390 (L"cursor-target_bush" from AA_WardCursor.package)
//      once via cSPUICursorManager::LoadCursor (0x00AF2400) and substitutes cursorId = 0x1390.
//      Gracefully falls back to the normal cursor if AA_WardCursor.package is absent.
const (
	wardUpdateSite    = 0x0056870C // call 0x00645130 (5 bytes) inside ability reticle update (0x00567A60)
	wardSetRadiusFn   = 0x00645130 // ReticleRenderer::SetCircleRadius(CpReticle*, float)
	wardCursorSite    = 0x00AF1D20 // mov eax,[ecx+0x18]; push esi; lea esi,[ecx+0x10] (7 bytes) in SetActiveCursor
	wardCursorResume  = 0x00AF1D27 // push edi (next instruction in SetActiveCursor)
	wardLoadCursorFn  = 0x00AF2400 // bool __thiscall cSPUICursorManager::LoadCursor(id, wideName, 1, 0, 0)
	wardActiveSlotVA  = 0x01977FB8 // dword: active targeting slot (1 = ward)
	wardGetGameSimFn  = 0x008EF090 // GameSim* __cdecl GetGameSim()
	wardGetLoSFn      = 0x008EF510 // cLineOfSight* __cdecl GetLoS(GameSim*)
	wardIsInGrassFn   = 0x009185E0 // bool __thiscall cLineOfSight::IsPositionInGrass(const float pos[2]*)

	wardBushCursorID = 0x1390 // custom green targeting cursor ID registered in cSPUICursorManager

	wardBushState     = 0x01C00100 // in .tls's slack after dragState (0x01C000C0..0x01C000EF)
	wardBushStateRoom = 0x10
	wardInGrass       = wardBushState     // dword: 1 when aiming Ward over grass/brush, else 0
	wardCursorLoaded  = wardBushState + 4 // dword: 0=unloaded, 1=loaded ok, 2=failed

	wardCursorOff = 0x50 // offset of SetActiveCursor hook inside .dgx's wardbush piece
	wardNameOff   = 0xD0 // offset of NUL-terminated UTF-16LE cursor name inside .dgx's wardbush piece
)

const wardBushCursorName = "cursor-target_bush"

var (
	wardUpdateOrig = mustHex("e81fca0d00")     // call 0x00645130
	wardCursorOrig = mustHex("8b4118568d7110") // mov eax,[ecx+0x18]; push esi; lea esi,[ecx+0x10]
)

// wardBushCode builds .dgx's wardbush piece: updateHook at +0x00, cursorHook at +wardCursorOff, UTF-16LE name at +wardNameOff.
func wardBushCode() []byte {
	va, room, _ := dgxPieceAt("wardbush")
	nameVA := va + wardNameOff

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
	hole := func() int { c = append(c, 0); return len(c) - 1 }
	patchRel8 := func(at, target int) {
		d := target - (at + 1)
		if d < -128 || d > 127 {
			panic("wardbush: rel8 branch out of range")
		}
		c[at] = byte(int8(d))
	}

	// --- +0x00: updateHook (called from 0x0056870C, tail-calls 0x00645130)
	// Stack at entry: [esp]=retAddr, [esp+4]=pReticle, [esp+8]=radius; ecx=ReticleRenderer*
	emit("60")                                      // pushad (esp -= 0x20 -> pReticle at [esp+0x24])
	emit("31c0")                                    // xor eax, eax
	emit("a3", le32(wardInGrass))                   // mov [wardInGrass], eax
	emit("833d", le32(wardActiveSlotVA), []byte{1}) // cmp dword ptr [wardActiveSlotVA], 1 (Ward slot?)
	emit("75")
	jNotWard := hole()

	emit("8b5c2424") // mov ebx, dword ptr [esp+0x24] ; ebx = pReticle
	emit("85db")     // test ebx, ebx
	emit("74")
	jNoReticle := hole()

	to("e8", wardGetGameSimFn) // call GetGameSim()
	emit("85c0")               // test eax, eax
	emit("74")
	jNoSim := hole()

	emit("50")             // push eax
	to("e8", wardGetLoSFn) // call GetLoS(sim)
	emit("83c404")         // add esp, 4
	emit("85c0")           // test eax, eax
	emit("74")
	jNoLoS := hole()

	emit("53")                // push ebx (pReticle -> float x, float y at +0x00/+0x04)
	emit("89c1")              // mov ecx, eax (this = pLoS)
	to("e8", wardIsInGrassFn) // call cLineOfSight::IsPositionInGrass(pReticle) (ret 4)
	emit("84c0")              // test al, al
	emit("74")
	jNotGrass := hole()

	emit("c705", le32(wardInGrass), le32(1)) // mov dword ptr [wardInGrass], 1

	doneOff := len(c)
	for _, j := range []int{jNotWard, jNoReticle, jNoSim, jNoLoS, jNotGrass} {
		patchRel8(j, doneOff)
	}
	emit("61")                // popad
	to("e9", wardSetRadiusFn) // jmp ReticleRenderer::SetCircleRadius

	if len(c) > wardCursorOff {
		panic("wardbush: updateHook exceeds wardCursorOff")
	}
	for len(c) < wardCursorOff {
		c = append(c, 0xCC)
	}

	// --- +wardCursorOff: cursorHook (jumped from 0x00AF1D20, returns to 0x00AF1D27)
	// Entry: ecx=cSPUICursorManager*, [esp+4]=cursorId
	emit("833d", le32(wardActiveSlotVA), []byte{1}) // cmp dword ptr [wardActiveSlotVA], 1
	emit("75")
	jCurNotWard := hole()
	emit("833d", le32(wardInGrass), []byte{0}) // cmp dword ptr [wardInGrass], 0
	emit("74")
	jCurNotGrass := hole()

	emit("8b442404")             // mov eax, dword ptr [esp+4] ; cursorId
	emit("2d", le32(0x138C))     // sub eax, 0x138C (target_default=0x138C, friendly=0x138D, enemy=0x138E)
	emit("83f802")               // cmp eax, 2
	emit("77")                   // ja normal
	jCurOther := hole()

	emit("a1", le32(wardCursorLoaded)) // mov eax, [wardCursorLoaded]
	emit("83f801")                     // cmp eax, 1
	emit("74")                         // je use_green
	jUseGreen := hole()
	emit("85c0") // test eax, eax (0 = not yet tried, 2 = failed)
	emit("75")   // jne normal
	jLoadFailed := hole()

	// Lazy-load 0x1390 ("cursor-target_bush") once on the main thread
	emit("51")                             // push ecx (save this)
	emit("6a00")                           // push 0
	emit("6a00")                           // push 0
	emit("6a01")                           // push 1
	emit("68", le32(nameVA))               // push L"cursor-target_bush"
	emit("68", le32(wardBushCursorID))     // push 0x1390
	to("e8", wardLoadCursorFn)             // call LoadCursor (thiscall, ret 0x14)
	emit("59")                             // pop ecx (restore this)
	emit("84c0")                           // test al, al
	emit("75")                             // jnz load_ok
	jLoadOk := hole()
	emit("c705", le32(wardCursorLoaded), le32(2)) // mov dword ptr [wardCursorLoaded], 2 (failed)
	emit("eb")                                    // jmp normal
	jAfterFail := hole()

	loadOkOff := len(c)
	patchRel8(jLoadOk, loadOkOff)
	emit("c705", le32(wardCursorLoaded), le32(1)) // mov dword ptr [wardCursorLoaded], 1

	useGreenOff := len(c)
	patchRel8(jUseGreen, useGreenOff)
	emit("c7442404", le32(wardBushCursorID)) // mov dword ptr [esp+4], 0x1390

	normalOff := len(c)
	for _, j := range []int{jCurNotWard, jCurNotGrass, jCurOther, jLoadFailed, jAfterFail} {
		patchRel8(j, normalOff)
	}
	emit("8b4118")             // mov eax, dword ptr [ecx+0x18]
	emit("56")                 // push esi
	emit("8d7110")             // lea esi, [ecx+0x10]
	to("e9", wardCursorResume) // jmp 0x00AF1D27

	if len(c) > wardNameOff {
		panic("wardbush: cursorHook exceeds wardNameOff")
	}
	for len(c) < wardNameOff {
		c = append(c, 0xCC)
	}

	c = append(c, wide(wardBushCursorName)...)
	if uint32(len(c)) > room {
		panic("wardbush: piece exceeds room")
	}
	return c
}

func wardBushSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("wardbush")
	callUpdate := append([]byte{0xE8}, le32(va-(wardUpdateSite+5))...)
	jmpCursor := append(append([]byte{0xE9}, le32((va+wardCursorOff)-(wardCursorSite+5))...), bytes.Repeat([]byte{0x90}, len(wardCursorOrig)-5)...)
	return []dragGrabSite{
		{wardUpdateSite, wardUpdateOrig, callUpdate},
		{wardCursorSite, wardCursorOrig, jmpCursor},
	}
}

// describeWardBush is Description["wardbush"]: "on", "as-shipped" or "unknown".
func describeWardBush(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range wardBushSites() {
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
		va, _, _ := dgxPieceAt("wardbush")
		want := wardBushCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

package exepatch

import (
	"bytes"
	"encoding/binary"
	"math"
)

// Attack Move on Cursor: when the Gameplay Option OptionAttackMoveCursor is on (off by default),
// world A-click ground commands (A + Left-Click at 0x00699CBF and Smart-Cast Attack Move at 0x0069C354)
// search visible hostile basic-attack targets within amcSearchRadius units of the cursor ground point
// and issue a targeted basic attack (0x006976A0) on the closest one to the cursor; if none is within
// range of the cursor, it falls back to normal Attack-Move (0x006974D0). Minimap A-clicks are untouched.
const (
	amcSiteWorldClick = 0x00699CBF // call 0x006974D0 inside A+Left-Click handler (0x00699C60)
	amcSiteSmartCast  = 0x0069C354 // call 0x006974D0 inside Smart-Cast Attack Move handler (0x0069C2DF)
	amcIssueAttackMov = 0x006974D0 // GameplayControls_IssueAttackMove(float x, float y, float z) __cdecl
	amcIssueBasicAtk  = 0x006976A0 // GameplayControls_IssueBasicAttackOnTarget(float x, float y, float z, uint32 id) __cdecl
	amcIsLocalDead    = 0x0066CE00 // bool __cdecl IsLocalPlayerDead(int)
	amcGetObjMgr      = 0x008EE530 // cGameObjectManager* __cdecl GetObjectManager()
	amcIterBegin      = 0x008E4930 // int __thiscall ObjMgrIterBegin(om)
	amcIterNext       = 0x008E4940 // cGameObject* __thiscall ObjMgrIterNext(om, int* it), ret 4
	amcIsVisible      = 0x00696430 // bool IsTargetVisible(esi=cGameObject*)
	amcIsTargetable   = 0x008A9C90 // bool __cdecl IsCombatantTargetable(cGameObject*)
	amcCanBasicTarget = 0x006962C0 // bool CanTargetAbility(eax=slot, stack=cGameObject*) __cdecl

	attackMoveCursorKey = 0xC571708B // FNV-1 of "optionattackmovecursor"
	amcSearchRadius     = 12.0       // world units around cursor (12.0^2 = 144.0)
)

var (
	amcWorldClickOrig = mustHex("e80cd8ffff") // call 0x006974D0 from 0x00699CBF
	amcSmartCastOrig  = mustHex("e877b1ffff") // call 0x006974D0 from 0x0069C354
)

// attackMoveCursorCode builds .dgx's attackmovecursor piece.
func attackMoveCursorCode() []byte {
	va, room, _ := dgxPieceAt("attackmovecursor")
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

	// 1. Check OptionAttackMoveCursor preference (default false -> normal Attack-Move)
	emit("8b0d", le32(appPrefs)) // mov ecx, [appPrefs]
	emit("85c9")                 // test ecx, ecx
	near("0f84", "fallback")     // jz fallback
	emit("68", le32(attackMoveCursorKey))
	to("e8", appPrefsGetBool) // call AppPrefs_GetBool (thiscall, ret 4)
	emit("84c0")              // test al, al
	near("0f84", "fallback")  // jz fallback

	// 2. Skip if spectating or local player dead/disabled
	to("e8", isSpectating)
	emit("84c0")
	near("0f85", "fallback")
	emit("6a00")
	to("e8", amcIsLocalDead)
	emit("83c404")
	emit("84c0")
	near("0f85", "fallback")

	// 3. Stack frame: [ebp+8]=x, [ebp+0xC]=y, [ebp+0x10]=z
	//    Locals: [ebp-0x10]=bestObjID, [ebp-0x14]=bestDist2, [ebp-0x18]=it, [ebp-0x1C]=curDist2
	emit("55" + "89e5" + "53" + "56" + "57" + "83ec10") // push ebp; mov ebp,esp; push ebx,esi,edi; sub esp,16
	to("e8", amcGetObjMgr)                              // call GetObjectManager()
	emit("85c0")                                        // test eax, eax
	near("0f84", "pop_fallback")                        // jz pop_fallback
	emit("89c3")                                        // mov ebx, eax (om)

	emit("c745f0", le32(0)) // mov dword [ebp-0x10], 0 (bestObjID)
	maxDist2 := math.Float32bits(amcSearchRadius * amcSearchRadius)
	emit("c745ec", le32(maxDist2)) // mov dword [ebp-0x14], 144.0f (bestDist2)
	emit("89d9")                   // mov ecx, ebx
	to("e8", amcIterBegin)         // call ObjMgrIterBegin(om)
	emit("8945e8")                 // mov [ebp-0x18], eax (it)

	// 4. Iterate all objects in ObjectManager
	label("loop_next")
	emit("8d45e8")        // lea eax, [ebp-0x18] (&it)
	emit("50")            // push eax
	emit("89d9")          // mov ecx, ebx (om)
	to("e8", amcIterNext) // call ObjMgrIterNext(om, &it) (thiscall, ret 4)
	emit("85c0")          // test eax, eax
	short("74", "loop_done")
	emit("89c6") // mov esi, eax (pObj)

	// Fast 2D squared distance filter around cursor (x, y)
	emit("f30f104610") // movss xmm0, [esi+0x10] (obj->x)
	emit("f30f5c4508") // subss xmm0, [ebp+0x08] (cursorX)
	emit("f30f59c0")   // mulss xmm0, xmm0
	emit("f30f104e14") // movss xmm1, [esi+0x14] (obj->y)
	emit("f30f5c4d0c") // subss xmm1, [ebp+0x0C] (cursorY)
	emit("f30f59c9")   // mulss xmm1, xmm1
	emit("f30f58c1")   // addss xmm0, xmm1
	emit("0f2f45ec")   // comiss xmm0, [ebp-0x14] (bestDist2)
	short("7a", "loop_next")
	short("73", "loop_next") // jae loop_next (skip if dist2 >= bestDist2 or NaN)
	emit("f30f1145e4")       // movss [ebp-0x1C], xmm0 (save curDist2)

	// Validate hostile basic-attack target using Dawngate's own validators
	to("e8", amcIsVisible) // esi = pObj
	emit("84c0")
	short("74", "loop_next")
	emit("56")
	to("e8", amcIsTargetable)
	emit("83c404")
	emit("84c0")
	short("74", "loop_next")
	emit("56" + "31c0") // push esi; xor eax, eax (slot 0 = Basic Attack)
	to("e8", amcCanBasicTarget)
	emit("83c404")
	emit("84c0")
	short("74", "loop_next")

	// Record new best target
	emit("8b45e4" + "8945ec") // mov eax,[ebp-0x1C]; mov [ebp-0x14],eax (bestDist2 = curDist2)
	emit("8b06" + "8945f0")   // mov eax,[esi]; mov [ebp-0x10],eax (bestObjID = pObj->mID)
	short("eb", "loop_next")

	// 5. Issue targeted basic attack on bestObjID, or fall back to normal Attack-Move
	label("loop_done")
	emit("8b45f0") // mov eax, [ebp-0x10] (bestObjID)
	emit("85c0")
	short("74", "pop_fallback")
	emit("50")         // push bestObjID
	emit("ff7510")     // push z
	emit("ff750c")     // push y
	emit("ff7508")     // push x
	to("e8", amcIssueBasicAtk)
	emit("83c410") // add esp, 0x10 (args)
	emit("83c410") // add esp, 0x10 (locals)
	emit("5f" + "5e" + "5b" + "5d" + "c3")

	label("pop_fallback")
	emit("83c410" + "5f" + "5e" + "5b" + "5d")
	label("fallback")
	to("e9", amcIssueAttackMov)

	for _, f := range fixups {
		rel := labels[f.label] - (f.at + f.size)
		if f.size == 1 {
			if rel < -128 || rel > 127 {
				panic("attackmovecursor: short jump to " + f.label + " out of range")
			}
			c[f.at] = byte(int8(rel))
		} else {
			binary.LittleEndian.PutUint32(c[f.at:], uint32(int32(rel)))
		}
	}
	if uint32(len(c)) > room {
		panic("attackmovecursor: cave exceeds .dgx room")
	}
	return c
}

func attackMoveCursorSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("attackmovecursor")
	return []dragGrabSite{
		{amcSiteWorldClick, amcWorldClickOrig, append([]byte{0xE8}, le32(va-(amcSiteWorldClick+5))...)},
		{amcSiteSmartCast, amcSmartCastOrig, append([]byte{0xE8}, le32(va-(amcSiteSmartCast+5))...)},
	}
}

// describeAttackMoveCursor is Description["attackmovecursor"]: "on", "as-shipped" or "unknown".
func describeAttackMoveCursor(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range attackMoveCursorSites() {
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
		va, _, _ := dgxPieceAt("attackmovecursor")
		code := attackMoveCursorCode()
		if got, err := img.bytesAt(va, len(code)); err == nil && bytes.Equal(got, code) {
			return "on"
		}
	}
	return "unknown"
}

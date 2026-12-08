package exepatch

import "bytes"

// Pin the Vanquish live-damage buff icon (Spell_Vanquish.dds) to slot 0 (always first) on both the player's own
// buff bar (MaxisBuffs) and the target-frame buff bar (MaxiscTargetBuffs).
//
// Both UI widgets share Buffs::Update (0x0040D210). At 0x0040D621, right after the persistent buff vector
// [edi+0xA0 .. edi+0xA4) (0x30-byte BuffEntry structs) has been updated and right before slots mcB0..mcB11 are
// rendered, hooking the 6-byte `mov ecx, [edi+0xA4]` into .dgx's vanqbuff piece:
//  1. Scans [edi+0xA0 .. edi+0xA4) for an entry whose eastl::string icon path ([+0x20]..[+0x24]) ends with
//     "spell_vanquish.dds" (ASCII case-insensitive).
//  2. If found at index k > 0, bubbles that 0x30-byte BuffEntry down to index 0 via in-place dword swaps, preserving
//     the exact relative order of all other buffs and keeping eastl::string heap pointers intact without allocation.
//  3. Re-indexes [entry+0x08] = 0..N-1 so Buffs.GetInfo / TargetBuffs.GetInfo hover tooltips always match each slot.
const (
	vanqBuffSite     = 0x0040D621 // mov ecx, dword ptr [edi+0xA4] (6 bytes) inside Buffs::Update (0x0040D210)
	vanqNeedleOffset = 0x90       // offset of the 18-byte lowercased/OR-0x20 suffix needle inside .dgx's vanqbuff piece
)

var (
	vanqBuffOrig = mustHex("8b8fa4000000") // mov ecx, dword ptr [edi+0xA4]
)

// vanqNeedleOr20 returns "spell_vanquish.dds" with every byte OR'd with 0x20 for fast case-insensitive suffix matching.
func vanqNeedleOr20() []byte {
	const raw = "spell_vanquish.dds"
	out := make([]byte, len(raw))
	for i := 0; i < len(raw); i++ {
		out[i] = raw[i] | 0x20
	}
	return out
}

// vanqBuffCode builds .dgx's vanqbuff piece: code at +0x00, 18-byte OR-0x20 suffix needle at +vanqNeedleOffset.
func vanqBuffCode() []byte {
	va, _, _ := dgxPieceAt("vanqbuff")
	needleVA := va + vanqNeedleOffset
	needle := vanqNeedleOr20()

	var c []byte
	emit := func(h string, tail ...[]byte) {
		c = append(c, mustHex(h)...)
		for _, t := range tail {
			c = append(c, t...)
		}
	}
	hole := func() int { c = append(c, 0); return len(c) - 1 }
	patchRel8 := func(at, target int) {
		d := target - (at + 1)
		if d < -128 || d > 127 {
			panic("vanqbuff: rel8 branch out of range")
		}
		c[at] = byte(int8(d))
	}

	emit("60")           // pushad
	emit("8bb7a0000000") // mov esi, dword ptr [edi+0xA0] ; begin
	emit("8b97a4000000") // mov edx, dword ptr [edi+0xA4] ; end
	emit("3bf2")         // cmp esi, edx
	emit("73")           // jae done
	jDone := hole()

	emit("8bde") // mov ebx, esi ; cur = begin
	scanLoop := len(c)
	emit("8b4320") // mov eax, dword ptr [ebx+0x20] ; mpBegin
	emit("85c0")   // test eax, eax
	emit("74")     // jz next_entry
	jNext1 := hole()
	emit("8b4b24")   // mov ecx, dword ptr [ebx+0x24] ; mpEnd
	emit("2bc8")     // sub ecx, eax ; len = mpEnd - mpBegin
	emit("83f912")   // cmp ecx, 18
	emit("72")       // jb next_entry
	jNext2 := hole()
	emit("8d4408ee") // lea eax, [eax+ecx-18] ; suffix = mpEnd - 18

	emit("33ed") // xor ebp, ebp ; i = 0
	cmpLoop := len(c)
	emit("8a0c28")                  // mov cl, byte ptr [eax+ebp]
	emit("80c920")                  // or cl, 0x20
	emit("3a8d", le32(needleVA))    // cmp cl, byte ptr [ebp+needleVA]
	emit("75")                      // jne next_entry
	jNext3 := hole()
	emit("45")     // inc ebp
	emit("83fd12") // cmp ebp, 18
	emit("72")     // jb cmp_loop
	jCmp := hole()
	patchRel8(jCmp, cmpLoop)

	// Matched Vanquish at ebx! If already at index 0 (ebx <= esi), jump straight to reindex.
	emit("3bde") // cmp ebx, esi
	emit("76")   // jbe reindex
	jAlready0 := hole()

	// Bubble ebx down to esi by swapping 12 dwords (0x30 bytes) with [ebx-0x30].
	bubbleLoop := len(c)
	emit("8d7bd0") // lea edi, [ebx-0x30]
	emit("6a0c")   // push 12
	emit("59")     // pop ecx
	swapLoop := len(c)
	emit("8b448bfc") // mov eax, dword ptr [ebx+ecx*4-4]
	emit("8b6c8ffc") // mov ebp, dword ptr [edi+ecx*4-4]
	emit("896c8bfc") // mov dword ptr [ebx+ecx*4-4], ebp
	emit("89448ffc") // mov dword ptr [edi+ecx*4-4], eax
	emit("e2")       // loop swap_dwords
	jSwap := hole()
	patchRel8(jSwap, swapLoop)
	emit("8bdf") // mov ebx, edi
	emit("3bde") // cmp ebx, esi
	emit("77")   // ja bubble_loop
	jBubble := hole()
	patchRel8(jBubble, bubbleLoop)
	emit("eb") // jmp reindex
	jReindex := hole()

	nextEntry := len(c)
	patchRel8(jNext1, nextEntry)
	patchRel8(jNext2, nextEntry)
	patchRel8(jNext3, nextEntry)
	emit("83c330") // add ebx, 0x30
	emit("3bda")   // cmp ebx, edx
	emit("72")     // jb scan_loop
	jScan := hole()
	patchRel8(jScan, scanLoop)

	// Always keep [entry+0x08] == index for every buff entry so GetInfo tooltips match slot positions.
	reindex := len(c)
	patchRel8(jAlready0, reindex)
	patchRel8(jReindex, reindex)
	emit("33c9") // xor ecx, ecx
	emit("8bde") // mov ebx, esi
	reindexLoop := len(c)
	emit("894b08") // mov dword ptr [ebx+8], ecx
	emit("41")     // inc ecx
	emit("83c330") // add ebx, 0x30
	emit("3bda")   // cmp ebx, edx
	emit("72")     // jb reindex_loop
	jReidx := hole()
	patchRel8(jReidx, reindexLoop)

	done := len(c)
	patchRel8(jDone, done)
	emit("61")           // popad
	emit("8b8fa4000000") // mov ecx, dword ptr [edi+0xA4]
	emit("c3")           // ret

	if len(c) > vanqNeedleOffset {
		panic("vanqbuff: code runs into needle")
	}
	c = append(c, make([]byte, vanqNeedleOffset-len(c))...)
	c = append(c, needle...)
	return c
}

func vanqBuffSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("vanqbuff")
	callSite := append(append([]byte{0xE8}, le32(va-(vanqBuffSite+5))...), 0x90)
	return []dragGrabSite{
		{vanqBuffSite, vanqBuffOrig, callSite},
	}
}

// describeVanqBuff is Description["vanqbuff"]: "on", "as-shipped" or "unknown".
func describeVanqBuff(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range vanqBuffSites() {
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
		va, _, _ := dgxPieceAt("vanqbuff")
		want := vanqBuffCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

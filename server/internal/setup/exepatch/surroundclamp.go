package exepatch

import "bytes"

// Clamp super-ultrawide / NVIDIA Surround lobby windows (e.g. 5760x1080 3x1 or 3840x1080 2x1)
// to 16:9 centered on the display so the 16:9 Scaleform login/lobby UI never launches stretched
// horizontally across multiple monitors.
//
// In Win32Window::UpdateWindowSizeAndPosition (0x00764170):
//   - At 0x007641B5, mFullscreen ([esi+0x0c]) is already checked: fullscreen/borderless in-match
//     returns early before reaching 0x007641E1, so this hook ONLY runs in windowed/lobby mode.
//   - At 0x007641E1 (9 bytes: 8b 56 40 8b 46 44 8b 4e 3c):
//       mov edx, dword ptr [esi + 0x40]  ; mTop
//       mov eax, dword ptr [esi + 0x44]  ; mRight
//       mov ecx, dword ptr [esi + 0x3c]  ; mLeft
//   - Hook 0x007641E1 into .dgx's surroundclamp cave:
//       width = mRight - mLeft, height = mBottom - mTop
//       if width > 0 && height > 0 && width*9 > height*22 (aspect > 2.44, strictly wider than 21:9):
//         newWidth = (height * 16) / 9
//         mLeft    = mLeft + (width - newWidth) / 2
//         mRight   = mLeft + newWidth
//       restore original 3 mov instructions and jump back to 0x007641EA.
//   - Normal 16:9, 16:10, and 21:9 monitors are completely unaffected; 32:9 and 48:9 Surround
//     spans open centered at crisp 16:9 automatically without needing a manual drag-resize.
const (
	surroundClampSite   = 0x007641E1 // mov edx,[esi+0x40]; mov eax,[esi+0x44]; mov ecx,[esi+0x3c] (9 bytes)
	surroundClampResume = 0x007641EA // push 0x361
)

var surroundClampOrig = mustHex("8b5640" + "8b4644" + "8b4e3c")

func surroundClampCode() []byte {
	va, room, _ := dgxPieceAt("surroundclamp")
	var c []byte
	labels := map[string]int{}
	type fixup struct {
		at    int
		label string
	}
	var fixups []fixup
	emit := func(h string) {
		c = append(c, mustHex(h)...)
	}
	short := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), label})
		c = append(c, 0)
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}
	label := func(name string) { labels[name] = len(c) }

	// width = mRight - mLeft, height = mBottom - mTop
	emit("8b4e3c")         // mov ecx, dword ptr [esi+0x3c]  ; mLeft
	emit("8b4644")         // mov eax, dword ptr [esi+0x44]  ; mRight
	emit("2bc1")           // sub eax, ecx                   ; eax = width
	short("7e", "done")    // jle done
	emit("8b5648")         // mov edx, dword ptr [esi+0x48]  ; mBottom
	emit("2b5640")         // sub edx, dword ptr [esi+0x40]  ; edx = height
	short("7e", "done")    // jle done

	// Check width*9 > height*22 (aspect > 2.444; leaves 16:9, 16:10, 21:9 untouched)
	emit("6bc809")         // imul ecx, eax, 9               ; ecx = width * 9
	emit("52")             // push edx                       ; save height
	emit("6bd216")         // imul edx, edx, 22              ; edx = height * 22
	emit("3bca")           // cmp ecx, edx
	emit("5a")             // pop edx                        ; restore height
	short("7e", "done")    // jle done

	// newWidth = (height * 16) / 9; center horizontally within original [mLeft, mRight]
	emit("50")             // push eax                       ; save oldWidth
	emit("c1e204")         // shl edx, 4                     ; edx = height * 16
	emit("8bc2")           // mov eax, edx
	emit("99")             // cdq
	emit("6a09")           // push 9
	emit("f73c24")         // idiv dword ptr [esp]           ; eax = newWidth
	emit("83c404")         // add esp, 4
	emit("59")             // pop ecx                        ; ecx = oldWidth
	emit("2bc8")           // sub ecx, eax                   ; ecx = oldWidth - newWidth
	emit("d1f9")           // sar ecx, 1                     ; ecx = (oldWidth - newWidth) / 2
	emit("034e3c")         // add ecx, dword ptr [esi+0x3c]  ; newLeft = mLeft + delta
	emit("894e3c")         // mov dword ptr [esi+0x3c], ecx  ; mLeft = newLeft
	emit("03c8")           // add ecx, eax                   ; newRight = newLeft + newWidth
	emit("894e44")         // mov dword ptr [esi+0x44], ecx  ; mRight = newRight

	label("done")
	c = append(c, surroundClampOrig...)
	to("e9", surroundClampResume)

	for _, f := range fixups {
		rel := labels[f.label] - (f.at + 1)
		if rel < -128 || rel > 127 {
			panic("surroundclamp: short jump out of range")
		}
		c[f.at] = byte(int8(rel))
	}
	if uint32(len(c)) > room {
		panic("surroundclamp: cave exceeds .dgx room")
	}
	return c
}

func surroundClampSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("surroundclamp")
	jmp := append(append([]byte{0xE9}, le32(va-(surroundClampSite+5))...), 0x90, 0x90, 0x90, 0x90)
	return []dragGrabSite{
		{surroundClampSite, surroundClampOrig, jmp},
	}
}

// describeSurroundClamp is Description["surroundclamp"]: "on", "as-shipped" or "unknown".
func describeSurroundClamp(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range surroundClampSites() {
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
		va, _, _ := dgxPieceAt("surroundclamp")
		want := surroundClampCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

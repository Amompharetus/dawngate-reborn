package exepatch

import "bytes"

// Fix Dawngate.exe occasionally leaving the lobby window maximized/fullscreen after a match ends.
//
// In Win32Window::SetFullscreen (0x007657A0):
//   - Entering fullscreen/borderless calls ShowWindow(mhWnd, SW_MAXIMIZE) at 0x00765956, setting
//     WS_MAXIMIZE (0x01000000) on mhWnd.
//   - Exiting fullscreen/borderless (0x00765962) calls SetWindowStyle(-1) -> ApplyWindowStyle
//     (0x00765980), and then calls UpdateWindowSizeAndPosition (0x00764170) at 0x00765977.
//   - Two bugs in ApplyWindowStyle (0x00765980) can leave WS_MAXIMIZE set when 0x00764170 runs:
//       1) 0x00765A2F executes `and edi, 0x7f30ffff` which clears WS_POPUP (0x80000000) but
//          preserves WS_MAXIMIZE (0x01000000) in GWL_STYLE.
//       2) If GWL_STYLE's masked bits already match mWin32Style (0x00765A16) or the window was
//          minimized/hidden from Alt-Tabbing out of fullscreen, ShowWindow(mhWnd, SW_SHOWNORMAL)
//          is skipped or restores into WS_MAXIMIZE.
//   - UpdateWindowSizeAndPosition (0x00764170) immediately returns without calling MoveWindow
//     whenever IsMinimized() or IsMaximized() (IsZoomed) is true, leaving the lobby fullscreen.
//
// Fix:
//   1) At 0x00765A2F, change `and edi, 0x7f30ffff` -> `and edi, 0x7e30ffff` to strip WS_MAXIMIZE.
//   2) Hook 0x00765977 (`call 0x00764170`) into .dgx's winrestore piece to unconditionally call
//      ShowWindow(mhWnd, SW_SHOWNORMAL) before tail-calling 0x00764170 so MoveWindow always runs.
const (
	winRestoreStyleSite  = 0x00765A2F // and edi, 0x7f30ffff (6 bytes) inside ApplyWindowStyle
	winRestoreCallSite   = 0x00765977 // call 0x00764170 (5 bytes) inside SetFullscreen(false)
	winRestoreUpdateFn   = 0x00764170 // Win32Window::UpdateWindowSizeAndPosition
	winRestoreShowWinIAT = 0x011AC784 // IAT slot for user32!ShowWindow
)

var (
	winRestoreStyleOrig = mustHex("81e7ffff307f") // and edi, 0x7f30ffff
	winRestoreStyleNew  = mustHex("81e7ffff307e") // and edi, 0x7e30ffff (also clears WS_MAXIMIZE)
	winRestoreCallOrig  = mustHex("e8f4e7ffff")   // call 0x00764170
)

func winRestoreCode() []byte {
	va, room, _ := dgxPieceAt("winrestore")
	var c []byte
	emit := func(h string) {
		c = append(c, mustHex(h)...)
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}

	// On entry: ecx = esi = Win32Window* ([esi+0x8c] = mhWnd).
	emit("8b868c000000") // mov  eax, dword ptr [esi + 0x8c]
	emit("6a01")         // push 1 (SW_SHOWNORMAL)
	emit("50")           // push eax (mhWnd)
	emit("ff15")         // call dword ptr [winRestoreShowWinIAT]
	c = append(c, le32(winRestoreShowWinIAT)...)
	emit("8bce")                   // mov  ecx, esi
	to("e9", winRestoreUpdateFn)   // jmp  0x00764170 (UpdateWindowSizeAndPosition)

	if uint32(len(c)) > room {
		panic("winrestore: cave exceeds .dgx room")
	}
	return c
}

func winRestoreSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("winrestore")
	call := append([]byte{0xE8}, le32(va-(winRestoreCallSite+5))...)
	return []dragGrabSite{
		{winRestoreStyleSite, winRestoreStyleOrig, winRestoreStyleNew},
		{winRestoreCallSite, winRestoreCallOrig, call},
	}
}

// describeWinRestore is Description["winrestore"]: "on", "as-shipped" or "unknown".
func describeWinRestore(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range winRestoreSites() {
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
		va, _, _ := dgxPieceAt("winrestore")
		want := winRestoreCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

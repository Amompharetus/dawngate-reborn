package exepatch

import "bytes"

// Clamp super-ultrawide / NVIDIA Surround lobby windows (e.g. 5760x1080 3x1 or 3840x1080 2x1)
// AND oversized widescreen / 21:9 lobby windows (e.g. 1920x1080 default on 2560x1080, or
// 2580x1451 on 3440x1440) so the windowed Dawngate lobby always fits cleanly above the taskbar.
//
// In Win32Window::UpdateWindowSizeAndPosition (0x00764170):
//   - At 0x007641B5, mFullscreen ([esi+0x0c]) is already checked: a fullscreen match returns early
//     before reaching 0x007641E1. A borderless match does not always: when the renderer resets a
//     match that is borderless already, it drops mFullscreen, sizes the window to the monitor at the
//     window's present left/top, and does not go borderless again (0x0096C9AB only does on a change).
//     The work-area clamp then left a 1920x1080 match as 1719x967 at 100,32.
//   - At 0x007641E1 (9 bytes: 8b 56 40 8b 46 44 8b 4e 3c):
//       mov edx, dword ptr [esi + 0x40]  ; mTop
//       mov eax, dword ptr [esi + 0x44]  ; mRight
//       mov ecx, dword ptr [esi + 0x3c]  ; mLeft
//   - Hook 0x007641E1 into .dgx's surroundclamp3 cave:
//       0) Borderless match: in a match (lobby flag 0x0144BC2C is 0) with the borderless setting on,
//          the rect becomes rcMonitor, whatever the monitor's size or shape, and 1) and 2) are skipped.
//       1) Super-ultrawide aspect clamp:
//          if width*9 > height*22 (aspect > 2.444, strictly wider than 21:9):
//            newWidth = (height * 16) / 9; center horizontally within [mLeft, mRight].
//       2) Monitor work-area clamp:
//          Query MonitorFromWindow(mhWnd, MONITOR_DEFAULTTONEAREST) + GetMonitorInfoA -> rcWork,
//          and AdjustWindowRectEx(&{0,0,0,0}, mWin32Style, FALSE, mWin32ExStyle) -> exact window chrome.
//          Compute available client area: availW = workW - chromeW, availH = workH - chromeH.
//          In the lobby, width and height both within 16 pixels of (availW, availH) or past it: the rect becomes
//          rcMonitor. The lobby has no full screen of its own, so this is how a player fills the screen: drag
//          the window until it covers it. Dragging an edge back in, or a smaller saved size, leaves it again.
//          Otherwise, if width > availW || height > availH:
//            Scale (width, height) proportionally into 15/16 (93.75%) of (availW, availH) and
//            center the outer window inside rcWork so the bottom chat/friends bar never hides
//            behind the Windows taskbar.
//       3) Restore registers, execute the original 3 mov instructions, and jump back to 0x007641EA.
//   - Normal lobby windows that already fit inside rcWork (e.g. 1280x720 or 1600x900 on 1080p,
//     or manual user resizes <= availW x availH) are completely untouched.
const (
	surroundClampSite            = 0x007641E1 // mov edx,[esi+0x40]; mov eax,[esi+0x44]; mov ecx,[esi+0x3c] (9 bytes)
	surroundClampResume          = 0x007641EA // push 0x361
	surroundMonitorFromWindowIAT = 0x011AC848 // USER32.dll!MonitorFromWindow
	surroundGetMonitorInfoAIAT   = 0x011AC7C0 // USER32.dll!GetMonitorInfoA
	surroundAdjustWindowRectIAT  = 0x011AC83C // USER32.dll!AdjustWindowRectEx
	surroundLobbyFlag            = 0x0144BC2C // byte: 1 in the lobby (its value at start-up), 0 in a match
	surroundPreferences          = 0x01BA411C // the settings object, null until it is made
	surroundIsBorderless         = 0x0096A2E0 // bool(): the borderless setting (property 0xD22E16E2)
)

var surroundClampOrig = mustHex("8b5640" + "8b4644" + "8b4e3c")

func surroundClampCode() []byte {
	va, room, _ := dgxPieceAt("surroundclamp3")
	var c []byte
	labels := map[string]int{}
	type fixup struct {
		at    int
		label string
		near  bool
	}
	var fixups []fixup
	emit := func(h string) {
		c = append(c, mustHex(h)...)
	}
	short := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), label, false})
		c = append(c, 0)
	}
	near := func(op, label string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), label, true})
		c = append(c, 0, 0, 0, 0)
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}
	callIAT := func(iat uint32) {
		emit("ff15")
		c = append(c, le32(iat)...)
	}
	label := func(name string) { labels[name] = len(c) }
	// queryMonitor fills mi for the window's monitor, or jumps to fail
	queryMonitor := func(fail string) {
		emit("6a02")         // push 2 (MONITOR_DEFAULTTONEAREST)
		emit("ffb68c000000") // push dword ptr [esi+0x8c]  ; mhWnd
		callIAT(surroundMonitorFromWindowIAT)
		emit("85c0")           // test eax, eax
		near("0f84", fail)     // jz   fail
		emit("c7450028000000") // mov  dword ptr [ebp+0x00], 0x28 ; mi.cbSize
		emit("55")             // push ebp                   ; &mi
		emit("50")             // push eax                   ; hMon
		callIAT(surroundGetMonitorInfoAIAT)
		emit("85c0")       // test eax, eax
		near("0f84", fail) // jz   fail
	}

	// Prologue: preserve ebx, edi, ebp and allocate 0x38 bytes on stack (ebp = frame base):
	//   [ebp+0x00..0x27] = MONITORINFO mi (cbSize=0x28, rcMonitor at +0x04..+0x10, rcWork at +0x14..+0x20)
	//   [ebp+0x28..0x37] = RECT chrome    (left=+0x28, top=+0x2c, right=+0x30, bottom=+0x34)
	emit("535755")         // push ebx; push edi; push ebp
	emit("83ec38")         // sub  esp, 0x38
	emit("89e5")           // mov  ebp, esp

	// Part 0: a borderless match fills its monitor
	emit("803d")
	c = append(append(c, le32(surroundLobbyFlag)...), 0) // cmp  byte ptr [lobby], 0
	short("75", "windowed")                              // jne  windowed
	emit("833d")
	c = append(append(c, le32(surroundPreferences)...), 0) // cmp  dword ptr [preferences], 0
	short("74", "windowed")                                // je   windowed
	to("e8", surroundIsBorderless)                         // call IsBorderless (keeps esi, edi, ebx, ebp)
	emit("84c0")                                           // test al, al
	short("74", "windowed")                                // je   windowed
	queryMonitor("windowed")
	label("fill")
	emit("8b450489463c") // mLeft   = rcMonitor.left
	emit("8b4508894640") // mTop    = rcMonitor.top
	emit("8b450c894644") // mRight  = rcMonitor.right
	emit("8b4510894648") // mBottom = rcMonitor.bottom
	near("e9", "done")   // jmp  done

	label("windowed")
	// edi = w = mRight - mLeft; ebx = h = mBottom - mTop
	emit("8b4644")         // mov  eax, dword ptr [esi+0x44]
	emit("2b463c")         // sub  eax, dword ptr [esi+0x3c]
	near("0f8e", "done")   // jle  done
	emit("89c7")           // mov  edi, eax
	emit("8b4648")         // mov  eax, dword ptr [esi+0x48]
	emit("2b4640")         // sub  eax, dword ptr [esi+0x40]
	near("0f8e", "done")   // jle  done
	emit("89c3")           // mov  ebx, eax

	// Part 1: Super-ultrawide aspect clamp (w*9 > h*22 -> newW = (h*16)/9, centered)
	emit("6bcf09")                 // imul ecx, edi, 9
	emit("6bd316")                 // imul edx, ebx, 22
	emit("3bca")                   // cmp  ecx, edx
	short("7e", "check_workarea")  // jle  check_workarea
	emit("89d8")                   // mov  eax, ebx
	emit("c1e004")                 // shl  eax, 4                ; h * 16
	emit("99")                     // cdq
	emit("6a09")                   // push 9
	emit("f73c24")                 // idiv dword ptr [esp]       ; eax = newW
	emit("83c404")                 // add  esp, 4
	emit("89f9")                   // mov  ecx, edi              ; oldW
	emit("29c1")                   // sub  ecx, eax
	emit("d1f9")                   // sar  ecx, 1                ; (oldW - newW) / 2
	emit("034e3c")                 // add  ecx, dword ptr [esi+0x3c]
	emit("894e3c")                 // mov  dword ptr [esi+0x3c], ecx
	emit("01c1")                   // add  ecx, eax
	emit("894e44")                 // mov  dword ptr [esi+0x44], ecx
	emit("89c7")                   // mov  edi, eax              ; w = newW

	// Part 2: Monitor work-area clamp (fits oversized 21:9 / high-DPI lobby windows cleanly above taskbar)
	label("check_workarea")
	queryMonitor("done")

	// Measure exact outer window chrome via AdjustWindowRectEx(&{0,0,0,0}, mWin32Style, FALSE, mWin32ExStyle)
	emit("31c0")                   // xor  eax, eax
	emit("89452889452c894530894534") // chrome = {0,0,0,0}
	emit("ffb6a0000000")           // push dword ptr [esi+0xa0]  ; mWin32ExStyle
	emit("6a00")                   // push 0                     ; bMenu = FALSE
	emit("ffb69c000000")           // push dword ptr [esi+0x9c]  ; mWin32Style
	emit("8d452850")               // lea  eax, [ebp+0x28]; push eax
	callIAT(surroundAdjustWindowRectIAT)
	emit("85c0")                   // test eax, eax
	short("75", "chrome_ok")       // jnz  chrome_ok
	emit("89452889452c894530894534") // fallback chrome = {0,0,0,0}

	label("chrome_ok")
	// ecx = availW = (rcWork.right - rcWork.left) - (chrome.right - chrome.left)
	emit("8b4d1c2b4d142b4d30034d28")
	emit("81f940010000")           // cmp  ecx, 320
	near("0f8c", "done")           // jl   done
	// edx = availH = (rcWork.bottom - rcWork.top) - (chrome.bottom - chrome.top)
	emit("8b55202b55182b553403552c")
	emit("81faf0000000")           // cmp  edx, 240
	near("0f8c", "done")           // jl   done

	// A lobby window that covers the work area, or all but 16 pixels of it, fills the monitor
	emit("8d4710")                                       // lea  eax, [edi+16]
	emit("39c8")                                         // cmp  eax, ecx
	short("7c", "not_filling")                           // jl   not_filling
	emit("8d4310")                                       // lea  eax, [ebx+16]
	emit("39d0")                                         // cmp  eax, edx
	short("7c", "not_filling")                           // jl   not_filling
	emit("803d")
	c = append(append(c, le32(surroundLobbyFlag)...), 0) // cmp  byte ptr [lobby], 0
	near("0f85", "fill")                                 // jne  fill
	label("not_filling")

	// Only clamp if outer window overflows rcWork (w > availW || h > availH)
	emit("39cf")                   // cmp  edi, ecx
	short("7f", "do_clamp")        // jg   do_clamp
	emit("39d3")                   // cmp  ebx, edx
	near("0f8e", "done")           // jle  done

	label("do_clamp")
	// Target comfortable box = 15/16 (93.75%) of (availW, availH), preserving w:h aspect ratio
	emit("6bc90fc1f904")           // imul ecx, ecx, 15; sar ecx, 4  ; ecx = capW
	emit("6bd20fc1fa04")           // imul edx, edx, 15; sar edx, 4  ; edx = capH
	emit("89f80fafc2")             // mov  eax, edi; imul eax, edx   ; eax = w * capH
	emit("52")                     // push edx                       ; save capH
	emit("89da0fafd1")             // mov  edx, ebx; imul edx, ecx   ; edx = h * capW
	emit("39d0")                   // cmp  eax, edx
	emit("5a")                     // pop  edx                       ; restore capH
	short("7f", "fit_by_width")    // jg   fit_by_width

	// Height-limited: newW = (w * capH) / h, newH = capH
	emit("89d1")                   // mov  ecx, edx                  ; ecx = capH
	emit("99f7fb")                 // cdq; idiv ebx                  ; eax = newW
	emit("89c789cb")               // mov  edi, eax; mov ebx, ecx
	short("eb", "apply_rect")      // jmp  apply_rect

	label("fit_by_width")
	// Width-limited: newW = capW, newH = (h * capW) / w
	emit("89d80fafc1")             // mov  eax, ebx; imul eax, ecx   ; eax = h * capW
	emit("99f7ff")                 // cdq; idiv edi                  ; eax = newH
	emit("89cf89c3")               // mov  edi, ecx; mov ebx, eax

	label("apply_rect")
	// Center outer window horizontally in rcWork:
	//   mLeft = workL + (workW - newW - chromeW)/2 - chrome.left; mRight = mLeft + newW
	emit("8b451c2b451429f82b4530034528d1f80345142b4528")
	emit("89463c01f8894644")       // mov [esi+0x3c], eax; add eax, edi; mov [esi+0x44], eax
	// Center outer window vertically in rcWork:
	//   mTop  = workT + (workH - newH - chromeH)/2 - chrome.top;  mBottom = mTop + newH
	emit("8b45202b451829d82b453403452cd1f80345182b452c")
	emit("89464001d8894648")       // mov [esi+0x40], eax; add eax, ebx; mov [esi+0x48], eax

	label("done")
	emit("89ec")                   // mov  esp, ebp
	emit("83c438")                 // add  esp, 0x38
	emit("5d5f5b")                 // pop  ebp; pop edi; pop ebx
	c = append(c, surroundClampOrig...)
	to("e9", surroundClampResume)

	for _, f := range fixups {
		if f.near {
			rel := int32(labels[f.label] - (f.at + 4))
			copy(c[f.at:f.at+4], le32(uint32(rel)))
		} else {
			rel := labels[f.label] - (f.at + 1)
			if rel < -128 || rel > 127 {
				panic("surroundclamp: short jump out of range")
			}
			c[f.at] = byte(int8(rel))
		}
	}
	if uint32(len(c)) > room {
		panic("surroundclamp: cave exceeds .dgx room")
	}
	return c
}

func surroundClampSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("surroundclamp3")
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
		va, _, _ := dgxPieceAt("surroundclamp3")
		want := surroundClampCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

package exepatch

import "bytes"

// Implement Scaleform AS3 flash.system.System.setClipboard(str) via Win32 clipboard APIs.
//
// In Dawngate.exe (Scaleform GFx), System::setClipboard at 0x00E15CA0 is an unimplemented stub
// that logs "The method class_::System::setClipboard() is not implemented" and returns without
// writing to the clipboard (ret 8).
//
// Calling convention (verified from ThunkFunc1 at 0x00E17060 and TextField::appendText at 0x00E69560):
//   - __thiscall void System::setClipboard(Value& result [esp+4], const ASString& str [esp+8]) -> ret 8
//   - ASString holds ASStringNode* at +0x00; ASStringNode holds NUL-terminated UTF-8 pData at +0x00.
//
// Hook 0x00E15CA0 (6 bytes: 8b 41 14 8b 48 40) to jump into .dgx's clipboard cave:
//   - Converts UTF-8 pData to UTF-16LE via KERNEL32!MultiByteToWideChar(CP_UTF8, 0, utf8, -1, ...)
//   - Writes CF_UNICODETEXT (13) via USER32!OpenClipboard / EmptyClipboard / SetClipboardData / CloseClipboard
//   - Frees global memory on any failure path and returns via ret 8.
const (
	clipboardSite = 0x00E15CA0 // mov eax,[ecx+0x14]; mov ecx,[eax+0x40] (6 bytes)
)

var clipboardOrig = mustHex("8b4114" + "8b4840")

func clipboardCode() []byte {
	_, room, _ := dgxPieceAt("clipboard")
	var c []byte
	labels := map[string]int{}
	type fixup struct {
		at    int
		label string
		rel32 bool
	}
	var fixups []fixup
	emit := func(h string) {
		c = append(c, mustHex(h)...)
	}
	jcc32 := func(op, lbl string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), lbl, true})
		c = append(c, 0, 0, 0, 0)
	}
	jcc8 := func(op, lbl string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), lbl, false})
		c = append(c, 0)
	}
	label := func(name string) { labels[name] = len(c) }

	// Preserve callee-saved registers ebx, esi, edi
	emit("53") // push ebx
	emit("56") // push esi
	emit("57") // push edi

	// arg2 = const ASString* str at [esp + 0x14] (12 saved + 4 ret + 4 arg1)
	emit("8b442414")       // mov eax, dword ptr [esp + 0x14]
	emit("85c0")           // test eax, eax
	jcc32("0f84", "done")  // jz done
	emit("8b00")           // mov eax, dword ptr [eax]          ; ASStringNode* node
	emit("85c0")           // test eax, eax
	jcc32("0f84", "done")  // jz done
	emit("8b30")           // mov esi, dword ptr [eax]          ; const char* utf8 = node->pData
	emit("85f6")           // test esi, esi
	jcc32("0f84", "done")  // jz done

	// wlen = MultiByteToWideChar(CP_UTF8=65001, 0, utf8, -1, NULL, 0)
	emit("6a00")           // push 0
	emit("6a00")           // push 0
	emit("6aff")           // push -1
	emit("56")             // push esi
	emit("6a00")           // push 0
	emit("68e9fd0000")     // push 65001 (CP_UTF8)
	emit("ff15fcc01a01")   // call dword ptr [0x011ac0fc]       ; KERNEL32!MultiByteToWideChar
	emit("85c0")           // test eax, eax
	jcc32("0f8e", "done")  // jle done
	emit("8bf8")           // mov edi, eax                      ; edi = wlen

	// OpenClipboard(NULL)
	emit("6a00")           // push 0
	emit("ff15e8c71a01")   // call dword ptr [0x011ac7e8]       ; USER32!OpenClipboard
	emit("85c0")           // test eax, eax
	jcc8("74", "done")     // jz done

	// EmptyClipboard()
	emit("ff15ecc71a01")   // call dword ptr [0x011ac7ec]       ; USER32!EmptyClipboard

	// hMem = GlobalAlloc(GMEM_MOVEABLE=2, wlen * 2)
	emit("8d043f")           // lea eax, [edi + edi]
	emit("50")               // push eax
	emit("6a02")             // push 2 (GMEM_MOVEABLE)
	emit("ff1570c21a01")     // call dword ptr [0x011ac270]       ; KERNEL32!GlobalAlloc
	emit("85c0")             // test eax, eax
	jcc8("74", "close_clip") // jz close_clip
	emit("8bd8")             // mov ebx, eax                      ; ebx = hMem

	// dst = GlobalLock(hMem)
	emit("53")             // push ebx
	emit("ff156cc21a01")   // call dword ptr [0x011ac26c]       ; KERNEL32!GlobalLock
	emit("85c0")           // test eax, eax
	jcc8("74", "free_mem") // jz free_mem

	// MultiByteToWideChar(CP_UTF8, 0, utf8, -1, dst, wlen)
	emit("57")             // push edi
	emit("50")             // push eax
	emit("6aff")           // push -1
	emit("56")             // push esi
	emit("6a00")           // push 0
	emit("68e9fd0000")     // push 65001 (CP_UTF8)
	emit("ff15fcc01a01")   // call dword ptr [0x011ac0fc]       ; KERNEL32!MultiByteToWideChar
	emit("50")             // push eax                          ; save conversion result

	// GlobalUnlock(hMem)
	emit("53")             // push ebx
	emit("ff1568c21a01")   // call dword ptr [0x011ac268]       ; KERNEL32!GlobalUnlock
	emit("58")             // pop eax                           ; restore conversion result
	emit("85c0")           // test eax, eax
	jcc8("7e", "free_mem") // jle free_mem

	// SetClipboardData(CF_UNICODETEXT=13, hMem)
	emit("53")               // push ebx
	emit("6a0d")             // push 13 (CF_UNICODETEXT)
	emit("ff15f0c71a01")     // call dword ptr [0x011ac7f0]       ; USER32!SetClipboardData
	emit("85c0")             // test eax, eax
	jcc8("75", "close_clip") // jnz close_clip (OS now owns hMem)

	label("free_mem")
	emit("53")           // push ebx
	emit("ff1564c21a01") // call dword ptr [0x011ac264]       ; KERNEL32!GlobalFree

	label("close_clip")
	emit("ff15f4c71a01") // call dword ptr [0x011ac7f4]       ; USER32!CloseClipboard

	label("done")
	emit("5f")     // pop edi
	emit("5e")     // pop esi
	emit("5b")     // pop ebx
	emit("c20800") // ret 8

	for _, f := range fixups {
		if f.rel32 {
			rel := uint32(int32(labels[f.label] - (f.at + 4)))
			copy(c[f.at:f.at+4], le32(rel))
		} else {
			rel := labels[f.label] - (f.at + 1)
			if rel < -128 || rel > 127 {
				panic("clipboard: short jump out of range")
			}
			c[f.at] = byte(int8(rel))
		}
	}
	if uint32(len(c)) > room {
		panic("clipboard: cave exceeds .dgx room")
	}
	return c
}

func clipboardSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("clipboard")
	jmp := append(append([]byte{0xE9}, le32(va-(clipboardSite+5))...), 0x90)
	return []dragGrabSite{
		{clipboardSite, clipboardOrig, jmp},
	}
}

// describeClipboard is Description["clipboard"]: "on", "as-shipped" or "unknown".
func describeClipboard(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range clipboardSites() {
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
		va, _, _ := dgxPieceAt("clipboard")
		want := clipboardCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

package exepatch

import "bytes"

// Suppress Dawngate.exe's native Play_UI_chat (InteractEvent 0x46) sound for Dawngate Reborn's
// internal team-chat protocol messages ("~DS|..." ally cooldown sync, "~DQ" sync query, and
// "~DP|..." HUD info pings, which play their own Play_In_Game_ping_generic SFX in PingChatFmt).
//
// In Dawngate.exe's chat dispatcher:
//   0x004A16A3: lea  ecx, [esi-4]
//   0x004A16A6: push edi                  ; ChatMessage* ([edi] = const char* UTF-8 message)
//   0x004A16A7: mov  dword ptr [esp+0x10], 2
//   0x004A16AF: call 0x0049C380           ; invokes Scaleform OnTeamMessage (PingChatFmt hides ~DS/~DQ)
//   0x004A16B4: jmp  0x004A0CB0           ; -> push 0x46 (Play_UI_chat); call 0x004A7D20; add esp, 4; fall into 0x004A0CBA
//
// Because OnTeamMessage unconditionally jumped to 0x004A0CB0, every silent ~DS cooldown sync
// broadcast triggered Play_UI_chat with no visible chat line (and spectators received ~DS from
// both teams, hearing all 10 players constantly). OnPVPMessage (0x004A14E9) and OnRoomMessage
// (0x004A15E1) already jump directly to 0x004A0CBA to skip Play_UI_chat.
//
// Hooking 0x004A16B4 into .dgx's chatsfx piece inspects [edi]: if non-NULL and starts with "~D",
// it jumps to 0x004A0CBA (no Play_UI_chat); otherwise it jumps to 0x004A0CB0 (stock behavior).
const (
	chatSfxTeamSite   = 0x004A16B4 // jmp 0x004A0CB0 (5 bytes) right after call 0x0049C380 (OnTeamMessage)
	chatSfxPlayTarget = 0x004A0CB0 // push 0x46; call 0x004A7D20 (PlayInteractEvent CHAT_MESSAGE); add esp, 4
	chatSfxSkipTarget = 0x004A0CBA // post-sound continuation (same jump target used by OnPVPMessage/OnRoomMessage)
)

var chatSfxTeamOrig = mustHex("e9f7f5ffff") // jmp 0x004A0CB0

func chatSfxCode() []byte {
	va, room, _ := dgxPieceAt("chatsfx")
	var c []byte
	emit := func(h string) {
		c = append(c, mustHex(h)...)
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}

	// edi = ChatMessage* (callee-saved across 0x0049C380; dereferenced at 0x004A0CBA).
	// eax and EFLAGS are dead on entry to both 0x004A0CB0 and 0x004A0CBA.
	emit("8b07")     // mov  eax, dword ptr [edi]  ; const char* msg (UTF-8, NUL-terminated)
	emit("85c0")     // test eax, eax
	emit("740b")     // je   play_sound            ; (+0x06 + 0x0B = +0x11)
	emit("80387e")   // cmp  byte ptr [eax], '~'   ; 0x7E (if '\0' or non-'~', never reads [eax+1])
	emit("7506")     // jne  play_sound            ; (+0x0B + 0x06 = +0x11)
	emit("80780144") // cmp  byte ptr [eax+1], 'D' ; 0x44 (~DS|, ~DQ, ~DP|)
	emit("7405")     // je   skip_sound            ; (+0x11 + 0x05 = +0x16)
	// play_sound (+0x11):
	to("e9", chatSfxPlayTarget) // jmp 0x004A0CB0
	// skip_sound (+0x16):
	to("e9", chatSfxSkipTarget) // jmp 0x004A0CBA

	if uint32(len(c)) > room {
		panic("chatsfx: cave exceeds .dgx room")
	}
	return c
}

func chatSfxSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("chatsfx")
	jmp := append([]byte{0xE9}, le32(va-(chatSfxTeamSite+5))...)
	return []dragGrabSite{
		{chatSfxTeamSite, chatSfxTeamOrig, jmp},
	}
}

// describeChatSfx is Description["chatsfx"]: "on", "as-shipped" or "unknown".
func describeChatSfx(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range chatSfxSites() {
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
		va, _, _ := dgxPieceAt("chatsfx")
		want := chatSfxCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

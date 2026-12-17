package exepatch

import (
	"bytes"
	"encoding/binary"
)

// Spectator support for Global.GetAbilityDescription (0x004ADBC0) so:
//   1. Parasite timer (modifier_DG_ParasiteTimer) displays automatically on the minimap in
//      Spectator mode without requiring a selected shaper.
//   2. Jungle camp timers (modifier_DG_CampTimer1 = Mortal/Team 1, modifier_DG_CampTimer2 = Spirit/Team 2)
//      respect the spectator's live Vision Mode (SpectatorState +0x1F: 2=Mortal, 4=Spirit,
//      6=Both Teams, 7=All/No Fog of War) regardless of which shaper (if any) is selected:
//        - CampTimer1 returns a Team 1 shaper iff (visionMask & 2) != 0, else NULL.
//        - CampTimer2 returns a Team 2 shaper iff (visionMask & 4) != 0, else NULL.
//      Non-spectators always go straight through stock GetLocalPlayerShaper(1), so players can
//      only ever read their own team's timers (zero enemy fog leak).
//
//   3. Spectator shaper target-panel sync (SpectatorState::SelectPlayerImpl at 0x00548431):
//      Clicking/selecting a Shaper in Spectator mode also writes the Shaper's ObjectID into
//      specData+0x04 (read by GetSelectedTarget -> TargetPanelUI & TargetBuffsUI), so Shapers
//      display their stats, items, and buffs in the top-left HUD identically to non-Shaper units
//      and normal gameplay, while keeping bottom-HUD selection & double-click follow intact.
//
// In Global.GetAbilityDescription (0x004ADBC0, ExternalInterface entry at 0x013DFF70):
//   0x004ADC6E: mov  ebp, eax     ; ebp = SPID (FNV-1a lowercase of arg0 modifier/ability name)
//   ...
//   0x004ADCD9: push 1
//   0x004ADCDB: call 0x0066CDA0   ; GetLocalPlayerShaper(1) -> NULL for spectators with no selection
//   0x004ADCE0: add  esp, 4
//   0x004ADCE3: mov  esi, eax
//   0x004ADCE5: cmp  esi, ebx     ; if NULL -> returns empty string
//
// In SpectatorState::SelectPlayerImpl (0x00548410):
//   0x00548412: mov  ebx, [esp+0xC] ; bl = player slot (0..9; already verified != 0xFF at 0x54841A)
//   0x0054842B: push 0
//   0x0054842D: mov  ebp, eax       ; nowLow (must preserve)
//   0x0054842F: mov  edi, edx       ; nowHigh (must preserve)
//   0x00548431: call 0x004A96B0     ; GetSpectatorHudData(0) -> specData* (hooked here)
//   0x00548436: mov  esi, eax
const (
	specTimersCallSite      = 0x004ADCDB // call 0x0066CDA0 (5 bytes) inside Global.GetAbilityDescription (0x004ADBC0)
	specTargetCallSite      = 0x00548431 // call 0x004A96B0 (5 bytes) inside SpectatorState::SelectPlayerImpl (0x00548410)
	specTimersGetLocalFn    = 0x0066CDA0 // GetLocalPlayerShaper(int allowSpecTarget) __cdecl
	specTimersIsSpecFn      = 0x0066D010 // IsLocalPlayerSpectating() __cdecl -> al
	specTimersGetStateFn    = 0x00549E90 // StateMachine::GetState(int id) __thiscall (ret 4)
	specTimersGetHudDataFn  = 0x004A96B0 // GetSpectatorHudData(int) __cdecl -> specData* (+0x04 = targetObjID, +0x10 = slot)
	specTimersGetBySlotFn   = 0x008F0D90 // GetPlayerBySlot(void* sim, int slot) __cdecl
	specTimersGetTeamFn     = 0x009120B0 // GetPlayerTeam(void* player) __cdecl -> al (1=Mortal, 2=Spirit)
	specTimersGetShaperFn   = 0x00911340 // GetPlayerShaper(void* player) __cdecl -> cGameObject*
	specTimersGameAppPtr    = 0x019768C0 // GameApp* (+0x08 = clientSim, +0x14 = stateMachine)
	specTimersGameClientPtr = 0x019768C4 // GameClient* (read by IsLocalPlayerSpectating)

	spidCampTimer1 = 0xDFDC8FBE // FNV-1a lowercase("modifier_DG_CampTimer1")
	spidCampTimer2 = 0xDFDC8FBD // FNV-1a lowercase("modifier_DG_CampTimer2")
)

var (
	specTimersCallOrig = mustHex("e8c0f01b00") // call 0x0066CDA0 from 0x004ADCDB
	specTargetCallOrig = mustHex("e87a12f6ff") // call 0x004A96B0 from 0x00548431
)

func specTimersBuild() ([]byte, uint32) {
	va, room, _ := dgxPieceAt("spectimers2")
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
	short := func(op, lbl string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 1, lbl})
		c = append(c, 0)
	}
	near := func(op, lbl string) {
		emit(op)
		fixups = append(fixups, fixup{len(c), 4, lbl})
		c = append(c, 0, 0, 0, 0)
	}
	label := func(name string) { labels[name] = len(c) }

	// Dispatch CampTimer1 (Mortal/Team 1) and CampTimer2 (Spirit/Team 2) by SPID in ebp.
	emit("81fd", le32(spidCampTimer1)) // cmp ebp, SPID("modifier_DG_CampTimer1")
	short("74", "camp_t1")             // je camp_t1
	emit("81fd", le32(spidCampTimer2)) // cmp ebp, SPID("modifier_DG_CampTimer2")
	short("74", "camp_t2")             // je camp_t2

	// Default path (modifier_DG_ParasiteTimer or any regular ability/item):
	// Call stock GetLocalPlayerShaper([esp+4]); if non-NULL, return immediately.
	emit("ff742404")               // push dword ptr [esp+4]
	to("e8", specTimersGetLocalFn) // call GetLocalPlayerShaper
	emit("83c404")                 // add esp, 4
	emit("85c0")                   // test eax, eax
	near("0f85", "ret_now")        // jne ret_now
	emit("33d2")                   // xor edx, edx (wantTeam = 0: any valid shaper)
	near("e9", "scan_team")        // jmp scan_team

	label("camp_t1")
	emit("ba", le32(1)) // mov edx, 1 (Mortal)
	short("eb", "check_spec")

	label("camp_t2")
	emit("ba", le32(2)) // mov edx, 2 (Spirit)

	label("check_spec")
	// NULL-safe guards before calling IsLocalPlayerSpectating (0x0066D010)
	emit("a1", le32(specTimersGameAppPtr))          // mov eax, [GameApp]
	emit("85c0")                                    // test eax, eax
	near("0f84", "stock_tail")                      // jz stock_tail
	emit("83780800")                                // cmp dword ptr [eax+8], 0 (clientSim)
	near("0f84", "stock_tail")                      // je stock_tail
	emit("833d", le32(specTimersGameClientPtr), []byte{0}) // cmp dword ptr [GameClient], 0
	near("0f84", "stock_tail")                      // je stock_tail
	emit("52")                                      // push edx (save wantTeam)
	to("e8", specTimersIsSpecFn)                    // call IsLocalPlayerSpectating() -> al
	emit("5a")                                      // pop edx (restore wantTeam)
	emit("84c0")                                    // test al, al
	near("0f84", "stock_tail")                      // jz stock_tail (normal player -> own shaper ONLY!)

	// Spectator: read live visionMask from pSpectatorState (+0x1F): 2=Mortal, 4=Spirit, 6=Both, 7=All.
	emit("a1", le32(specTimersGameAppPtr)) // mov eax, [GameApp]
	emit("8b4814")                         // mov ecx, [eax+0x14] (StateMachine*)
	emit("85c9")                           // test ecx, ecx
	short("74", "vis_default")             // jz vis_default
	emit("52")                             // push edx (save wantTeam)
	emit("6a06")                           // push 6 (kGameStateSpectator)
	to("e8", specTimersGetStateFn)         // call StateMachine::GetState(6) (__thiscall, ret 4)
	emit("5a")                             // pop edx (restore wantTeam)
	emit("85c0")                           // test eax, eax
	short("74", "vis_default")             // jz vis_default
	emit("0fb6481f")                       // movzx ecx, byte ptr [eax+0x1F]
	short("eb", "test_vis")

	label("vis_default")
	emit("b9", le32(6)) // mov ecx, 6 (default Both Teams)

	label("test_vis")
	// Mortal (team 1) requires bit 1 (mask & 2); Spirit (team 2) requires bit 2 (mask & 4).
	emit("80fa01")            // cmp dl, 1
	short("75", "test_t2")    // jne test_t2
	emit("f6c102")            // test cl, 2
	near("0f84", "ret_null")  // jz ret_null
	short("eb", "scan_team")  // jmp scan_team

	label("test_t2")
	emit("f6c104")           // test cl, 4
	near("0f84", "ret_null") // jz ret_null

	// Scan player slots 0..9 on clientSim for a shaper matching wantTeam (dl: 0=any, 1=Mortal, 2=Spirit).
	label("scan_team")
	emit("53" + "56" + "57")                 // push ebx; push esi; push edi
	emit("8bfa")                             // mov edi, edx (wantTeam)
	emit("8b35", le32(specTimersGameAppPtr)) // mov esi, [GameApp]
	emit("85f6")                             // test esi, esi
	short("74", "scan_fail")                 // jz scan_fail
	emit("8b7608")                           // mov esi, [esi+8] (clientSim)
	emit("85f6")                             // test esi, esi
	short("74", "scan_fail")                 // jz scan_fail
	emit("33db")                             // xor ebx, ebx (slot = 0)

	label("slot_loop")
	emit("53" + "56")               // push ebx (slot); push esi (clientSim)
	to("e8", specTimersGetBySlotFn) // call GetPlayerBySlot
	emit("83c408")                  // add esp, 8
	emit("85c0")                    // test eax, eax
	short("74", "next_slot")        // jz next_slot
	emit("85ff")                    // test edi, edi (wantTeam == 0?)
	short("74", "get_shaper")       // jz get_shaper
	emit("50" + "50")               // push eax (save player); push eax (arg0)
	to("e8", specTimersGetTeamFn)   // call GetPlayerTeam(player) -> al
	emit("83c404")                  // add esp, 4
	emit("0fb6c8")                  // movzx ecx, al
	emit("58")                      // pop eax (restore player)
	emit("3bcf")                    // cmp ecx, edi (team == wantTeam?)
	short("75", "next_slot")        // jne next_slot

	label("get_shaper")
	emit("50")                      // push eax (player)
	to("e8", specTimersGetShaperFn) // call GetPlayerShaper
	emit("83c404")                  // add esp, 4
	emit("85c0")                    // test eax, eax
	short("74", "next_slot")        // jz next_slot
	emit("83b8e008000000")          // cmp dword ptr [eax+0x8E0], 0 (combatant valid)
	short("74", "next_slot")        // je next_slot
	emit("83b8c808000000")          // cmp dword ptr [eax+0x8C8], 0 (AgentSummary valid)
	short("75", "scan_done")        // jne scan_done

	label("next_slot")
	emit("43")               // inc ebx
	emit("83fb0a")           // cmp ebx, 10
	short("7c", "slot_loop") // jl slot_loop

	label("scan_fail")
	emit("33c0") // xor eax, eax

	label("scan_done")
	emit("5f" + "5e" + "5b" + "c3") // pop edi; pop esi; pop ebx; ret

	label("ret_null")
	emit("33c0") // xor eax, eax
	label("ret_now")
	emit("c3") // ret

	label("stock_tail")
	to("e9", specTimersGetLocalFn) // tail-call GetLocalPlayerShaper([esp+4])

	// Entry 2: SpectatorState::SelectPlayerImpl hook (0x00548431).
	// Preserves ebx (bl = slot 0..9), ebp (nowLow), edi (nowHigh), esi.
	// Calls GetSpectatorHudData([esp+4]), syncs [specData+4] = player->shaperObjID, returns specData.
	targetOff := uint32(len(c))
	emit("ff742404")                // push dword ptr [esp+4]
	to("e8", specTimersGetHudDataFn) // call GetSpectatorHudData(0) -> eax = specData*
	emit("83c404")                  // add esp, 4
	emit("85c0")                    // test eax, eax
	short("74", "tgt_done")         // jz tgt_done
	emit("56")                      // push esi
	emit("8bf0")                    // mov esi, eax (esi = specData*)
	emit("a1", le32(specTimersGameAppPtr)) // mov eax, [GameApp]
	emit("85c0")                    // test eax, eax
	short("74", "tgt_restore")      // jz tgt_restore
	emit("8b4008")                  // mov eax, [eax+8] (clientSim)
	emit("85c0")                    // test eax, eax
	short("74", "tgt_restore")      // jz tgt_restore
	emit("0fb6cb")                  // movzx ecx, bl (player slot)
	emit("51" + "50")               // push ecx (slot); push eax (clientSim)
	to("e8", specTimersGetBySlotFn) // call GetPlayerBySlot(sim, slot) -> cPlayer*
	emit("83c408")                  // add esp, 8
	emit("85c0")                    // test eax, eax
	short("74", "tgt_restore")      // jz tgt_restore
	emit("8b400c")                  // mov eax, [eax+0x0C] (player->shaperObjID)
	emit("894604")                  // mov [esi+4], eax (specData->targetObjID = shaperObjID)
	label("tgt_restore")
	emit("8bc6")                    // mov eax, esi (return specData*)
	emit("5e")                      // pop esi
	label("tgt_done")
	emit("c3")                      // ret

	for _, f := range fixups {
		rel := labels[f.label] - (f.at + f.size)
		if f.size == 1 {
			if rel < -128 || rel > 127 {
				panic("spectimers: short jump to " + f.label + " out of range")
			}
			c[f.at] = byte(int8(rel))
		} else {
			binary.LittleEndian.PutUint32(c[f.at:], uint32(int32(rel)))
		}
	}
	if uint32(len(c)) > room {
		panic("spectimers: cave exceeds .dgx room")
	}
	return c, targetOff
}

func specTimersCode() []byte {
	code, _ := specTimersBuild()
	return code
}

func specTimersSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("spectimers2")
	_, targetOff := specTimersBuild()
	callDesc := append([]byte{0xE8}, le32(va-(specTimersCallSite+5))...)
	callTarget := append([]byte{0xE8}, le32((va+targetOff)-(specTargetCallSite+5))...)
	return []dragGrabSite{
		{specTimersCallSite, specTimersCallOrig, callDesc},
		{specTargetCallSite, specTargetCallOrig, callTarget},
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
		va, _, _ := dgxPieceAt("spectimers2")
		want := specTimersCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

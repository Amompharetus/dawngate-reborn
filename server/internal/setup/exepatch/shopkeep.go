package exepatch

import "bytes"

// Prevent the item shop from briefly unselecting/disabling an item on purchase before ShopRefund reselects it.
//
// In ItemShopUI_Update (0x004CA680):
//   1) When the player's gold changes (0x004CA6FA), if mInteractionType != 1 (Sell), C++ calls
//      UpdateTransactionStrip (0x004C4AE0) at 0x004CA783 BEFORE checking whether inventory also changed.
//      After buying an item, CanBuyItem now returns 0 (out of gold / already owned), so 0x004C4AE0 sets
//      mInteractionType = 4 and calls SetInteraction(4, 0x3b), hiding the Purchase button / showing
//      "Not enough Vim" for 1+ frames until ShopRefund.as detects the purchase and reselects the slot.
//   2) Even if 0x004CA783 is skipped, the inventory-changed block at 0x004CA970 clears mSelectedInvSlot
//      to 0xb and calls UpdateTransactionStrip (0x004C4AE0) again at 0x004CA994.
//
// Fix:
//   1) Hook 0x004CA783 (`call 0x004C4AE0`) into shopkeep_gold: when mInteractionType is Buy (2) or
//      Upgrade (3), gold decreased (newGold < mLastGold), and GetInventoryVersion(player) != mLastInvVer,
//      a purchase just completed in this update — write sentinel 0x7f to mSelectedInvSlot ([esi+0x31a8])
//      and skip 0x004C4AE0 (ret 8).
//   2) Hook 0x004CA970 (`mov dword ptr [esi+0x31a8], 0xb`) into shopkeep_inv: always restore
//      mSelectedInvSlot to 0xb; if it held the 0x7f sentinel, jump straight to 0x004CA999 (skipping the
//      second 0x004C4AE0 call) so the item stays cleanly selected until ShopRefund's OnInvClicked runs.
const (
	shopKeepGoldSite   = 0x004CA783 // call 0x004C4AE0 (5 bytes) in ItemShopUI_Update gold-changed block
	shopKeepInvSite    = 0x004CA970 // mov dword ptr [esi+0x31a8], 0xb (10 bytes) in inventory-changed block
	shopKeepInvResume  = 0x004CA97A // normal continuation after 0x004CA970
	shopKeepInvSkip    = 0x004CA999 // pop edi (skips second 0x004C4AE0 call)
	shopKeepUpdateFn   = 0x004C4AE0 // ItemShopUI::UpdateTransactionStrip(__thiscall, 2 args -> ret 8)
	shopKeepGetInvVer  = 0x00911A10 // LabsPlayer::GetInventoryVersion(__cdecl, 1 arg)
	shopKeepInvOffset  = 0x40       // offset of shopkeep_inv within the shopkeep piece
)

var (
	shopKeepGoldOrig = mustHex("e858a3ffff")             // call 0x004C4AE0
	shopKeepInvOrig  = mustHex("c786a83100000b000000")   // mov dword ptr [esi+0x31a8], 0xb
)

func shopKeepCode() []byte {
	va, room, _ := dgxPieceAt("shopkeep")
	var c []byte
	emit := func(h string) {
		c = append(c, mustHex(h)...)
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}

	// shopkeep_gold (offset 0x00):
	// Entry: esi=ecx=ItemShopUI*, ebp=LabsPlayer*, edi=newGold, stack=[ret, item, 0]
	emit("8b869c310000")           // mov  eax, dword ptr [esi + 0x319c]
	emit("83f802")                 // cmp  eax, 2 (kInteractBuy)
	emit("7405")                   // je   check_gold (+5)
	emit("83f803")                 // cmp  eax, 3 (kInteractUpgrade)
	emit("7528")                   // jne  orig_call (+40)
	// check_gold (offset 0x10):
	emit("3bbea4160000")           // cmp  edi, dword ptr [esi + 0x16a4] (newGold < oldGold?)
	emit("7d20")                   // jge  orig_call (+32)
	emit("55")                     // push ebp (player)
	to("e8", shopKeepGetInvVer)    // call 0x00911A10 (GetInventoryVersion)
	emit("83c404")                 // add  esp, 4
	emit("3b86a0160000")           // cmp  eax, dword ptr [esi + 0x16a0] (invVer != oldInvVer?)
	emit("740d")                   // je   orig_call_restore (+13)
	emit("c786a83100007f000000")   // mov  dword ptr [esi + 0x31a8], 0x7f (sentinel)
	emit("c20800")                 // ret  8
	// orig_call_restore (offset 0x36):
	emit("8bce")                   // mov  ecx, esi
	// orig_call (offset 0x38):
	to("e9", shopKeepUpdateFn)     // jmp  0x004C4AE0

	// Pad to shopKeepInvOffset (0x40)
	for len(c) < shopKeepInvOffset {
		c = append(c, 0xCC)
	}

	// shopkeep_inv (offset 0x40):
	emit("83bea83100007f")         // cmp  dword ptr [esi + 0x31a8], 0x7f
	emit("c786a83100000b000000")   // mov  dword ptr [esi + 0x31a8], 0xb (preserves ZF)
	to("0f84", shopKeepInvSkip)    // je   0x004CA999 (skip second 0x004C4AE0)
	to("e9", shopKeepInvResume)    // jmp  0x004CA97A (normal path)

	if uint32(len(c)) > room {
		panic("shopkeep: cave exceeds .dgx room")
	}
	return c
}

func shopKeepSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("shopkeep")
	callGold := append([]byte{0xE8}, le32(va-(shopKeepGoldSite+5))...)
	jmpInv := append([]byte{0xE9}, le32((va+shopKeepInvOffset)-(shopKeepInvSite+5))...)
	jmpInv = append(jmpInv, 0x90, 0x90, 0x90, 0x90, 0x90)
	return []dragGrabSite{
		{shopKeepGoldSite, shopKeepGoldOrig, callGold},
		{shopKeepInvSite, shopKeepInvOrig, jmpInv},
	}
}

// describeShopKeep is Description["shopkeep"]: "on", "as-shipped" or "unknown".
func describeShopKeep(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range shopKeepSites() {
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
		va, _, _ := dgxPieceAt("shopkeep")
		want := shopKeepCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}

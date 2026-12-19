package blaze

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"dawngate/server/internal/content"
	"dawngate/server/internal/gmshost"
	"dawngate/server/internal/store"
)

func TestEncodeSetPerkWireFormat(t *testing.T) {
	ps := gmshost.PerkPage{
		ID:      3,
		Version: 7,
		Attributes: []gmshost.PerkAttribute{
			{Attribute: 0, Op: 1, Milli: 12500}, // Power +12.5
			{Attribute: 2, Op: 2, Milli: 3500},  // MaxHealth +3.5%
		},
		Modifiers: []string{"modifier_Perk_Colossus"},
	}
	sp := encodeSetPerk(4, ps)
	line, err := gmshost.Encode(sp)
	if err != nil {
		t.Fatalf("Encode(SetPerk): %v", err)
	}
	got := string(line)
	// Exact fixed prefix and key order expected by dgsim.dll's ControlClient::Take hook
	wantPrefix := `{"t":"setPerk","i":4,"p":3,"v":7,"a":"`
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("wire prefix mismatch:\n got: %s\nwant: %s...", got, wantPrefix)
	}
	if !strings.Contains(got, `","m":"`) {
		t.Fatalf("missing ,\"m\":\" separator in %s", got)
	}
	if len(strings.TrimRight(got, "\n")) < 40 {
		t.Fatalf("wire line shorter than dgsim.dll 40-byte fast check: %s", got)
	}

	// Verify attribute binary encoding (8 bytes per LoadoutAttribute)
	ab, err := hex.DecodeString(sp.Attrs)
	if err != nil || len(ab) != 16 {
		t.Fatalf("attrs hex len=%d err=%v", len(ab), err)
	}
	if ab[0] != 0 || ab[1] != 1 || ab[2] != 0 || ab[3] != 0 {
		t.Fatalf("attr[0] header=%x", ab[:4])
	}
	if v := math.Float32frombits(binary.LittleEndian.Uint32(ab[4:8])); math.Abs(float64(v)-12.5) > 1e-5 {
		t.Fatalf("attr[0] val=%v want 12.5", v)
	}
	if ab[8] != 2 || ab[9] != 2 {
		t.Fatalf("attr[1] header=%x", ab[8:12])
	}
	if v := math.Float32frombits(binary.LittleEndian.Uint32(ab[12:16])); math.Abs(float64(v)-3.5) > 1e-5 {
		t.Fatalf("attr[1] val=%v want 3.5", v)
	}

	// Verify modifier SPID binary encoding (4 bytes LE FNV-1 lowercase)
	mb, err := hex.DecodeString(sp.Mods)
	if err != nil || len(mb) != 4 {
		t.Fatalf("mods hex len=%d err=%v", len(mb), err)
	}
	if gotID, wantID := binary.LittleEndian.Uint32(mb), content.AssetID("modifier_Perk_Colossus"); gotID != wantID {
		t.Fatalf("mod SPID=%#x want %#x", gotID, wantID)
	}

	// Empty page must still satisfy >= 40 bytes and round-trip via gmshost.Decode
	emptySP := encodeSetPerk(0, gmshost.PerkPage{ID: 1, Version: 1})
	emptyLine, err := gmshost.Encode(emptySP)
	if err != nil {
		t.Fatalf("Encode empty SetPerk: %v", err)
	}
	if len(strings.TrimRight(string(emptyLine), "\n")) < 40 {
		t.Fatalf("empty SetPerk shorter than 40 bytes: %q", string(emptyLine))
	}
	decoded, err := gmshost.Decode(emptyLine)
	if err != nil {
		t.Fatalf("Decode empty SetPerk: %v", err)
	}
	if _, ok := decoded.(gmshost.SetPerk); !ok {
		t.Fatalf("Decode returned %T, want gmshost.SetPerk", decoded)
	}
}

func TestSanitizePerkPageName(t *testing.T) {
	if got := sanitizePerkPageName("  My \nCarry\tBuild!  ", "Page 1"); got != "My CarryBuild!" {
		t.Fatalf("got %q", got)
	}
	if got := sanitizePerkPageName("   \x00\x1f  ", "Page 2"); got != "Page 2" {
		t.Fatalf("empty fallback got %q", got)
	}
	long := strings.Repeat("A", 50)
	if got := sanitizePerkPageName(long, "Page 1"); len(got) != maxPerkPageNameLen {
		t.Fatalf("len=%d want %d", len(got), maxPerkPageNameLen)
	}
}

func TestPerkSaveReqUnmarshalAndWire(t *testing.T) {
	raw := `{"id":2,"name":"Shaper Select Build","shapes":[{"id":287856852,"cell":0,"rot":1,"gems":[{"id":279208832,"s":0}]}]}`
	var req PerkSaveReq
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.ID != 2 || req.Name != "Shaper Select Build" || len(req.Shapes) != 1 || len(req.Shapes[0].Gems) != 1 {
		t.Fatalf("unexpected req: %+v", req)
	}
	w := toPerkPageWire(store.PerkPage{ID: 2, Name: "Test", Version: 3})
	if w.Shapes == nil {
		t.Fatalf("expected non-nil empty slice for JSON []")
	}
}

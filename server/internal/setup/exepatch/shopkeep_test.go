package exepatch

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestShopKeep(t *testing.T) {
	orig := SyntheticExe()
	modB := bytes.Repeat([]byte{0x5A}, 128)

	patched, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noShopKeep, _, err := Patch(orig, modB, Options{NoShopKeep: true})
	if err != nil {
		t.Fatal(err)
	}
	noDgx, _, err := Patch(orig, modB, Options{NoDgx: true})
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{
		{"untouched", orig, "as-shipped"},
		{"patched", patched, "on"},
		{"NoShopKeep", noShopKeep, "as-shipped"},
		{"NoDgx", noDgx, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["shopkeep"] != c.want {
			t.Errorf("%s: describe shopkeep %q, want %q (%v)", c.name, d["shopkeep"], c.want, err)
		}
	}

	code := shopKeepCode()
	if len(code) != 92 {
		t.Fatalf("shopkeep cave len=%d, want 92 (hex=%s)", len(code), hex.EncodeToString(code))
	}

	corrupt := bytes.Clone(patched)
	img, _ := parsePE(corrupt)
	va, _, _ := dgxPieceAt("shopkeep")
	off, _ := img.offset(va, 1)
	corrupt[off] ^= 0xFF
	if d, err := Describe(corrupt); err != nil || d["shopkeep"] != "unknown" {
		t.Errorf("corrupt cave: describe shopkeep %q, want unknown (%v)", d["shopkeep"], err)
	}
}

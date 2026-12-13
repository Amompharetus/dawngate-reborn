package exepatch

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestWinRestore(t *testing.T) {
	orig := SyntheticExe()
	p, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noWinRestore, _, err := Patch(orig, modB, Options{NoWinRestore: true})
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
		{"patched", p, "on"},
		{"NoWinRestore", noWinRestore, "as-shipped"},
		{"NoDgx", noDgx, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["winrestore"] != c.want {
			t.Errorf("%s: describe winrestore %q, want %q (%v)", c.name, d["winrestore"], c.want, err)
		}
	}
	code := winRestoreCode()
	if len(code) != 22 {
		t.Fatalf("winrestore cave len=%d, want 22 (hex=%s)", len(code), hex.EncodeToString(code))
	}
	corrupt := bytes.Clone(p)
	img, _ := parsePE(corrupt)
	va, _, _ := dgxPieceAt("winrestore")
	off, _ := img.offset(va, 1)
	corrupt[off] ^= 0xFF
	if d, err := Describe(corrupt); err != nil || d["winrestore"] != "unknown" {
		t.Errorf("corrupt cave: describe winrestore %q, want unknown (%v)", d["winrestore"], err)
	}
}

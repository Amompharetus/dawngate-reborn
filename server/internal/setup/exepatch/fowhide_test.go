package exepatch

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestFowHide(t *testing.T) {
	orig := SyntheticExe()
	mod := bytes.Repeat([]byte{0x5A}, 128)

	patched, _, err := Patch(orig, mod, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noFowHide, _, err := Patch(orig, mod, Options{NoFowHide: true})
	if err != nil {
		t.Fatal(err)
	}
	noDgx, _, err := Patch(orig, mod, Options{NoDgx: true})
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
		{"NoFowHide", noFowHide, "as-shipped"},
		{"NoDgx", noDgx, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["fowhide"] != c.want {
			t.Errorf("%s: describe fowhide %q, want %q (%v)", c.name, d["fowhide"], c.want, err)
		}
	}

	code := fowHideCode()
	if len(code) != 0x60 {
		t.Fatalf("fowhide cave len=%d, want 96 (hex=%s)", len(code), hex.EncodeToString(code))
	}

	corrupt := bytes.Clone(patched)
	img, _ := parsePE(corrupt)
	va, _, _ := dgxPieceAt("fowhide")
	off, _ := img.offset(va, 1)
	corrupt[off] ^= 0xFF
	if d, err := Describe(corrupt); err != nil || d["fowhide"] != "unknown" {
		t.Errorf("corrupt cave: describe fowhide %q, want unknown (%v)", d["fowhide"], err)
	}
}

package exepatch

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestChatSfx(t *testing.T) {
	orig := SyntheticExe()
	full, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noChatSfx, _, err := Patch(orig, modB, Options{NoChatSfx: true})
	if err != nil {
		t.Fatal(err)
	}
	nodgx, _, err := Patch(orig, modB, Options{NoDgx: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{
		{"orig", orig, "as-shipped"},
		{"full", full, "on"},
		{"NoChatSfx", noChatSfx, "as-shipped"},
		{"NoDgx", nodgx, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["chatsfx"] != c.want {
			t.Errorf("%s: describe chatsfx %q, want %q (%v)", c.name, d["chatsfx"], c.want, err)
		}
	}
	code := chatSfxCode()
	if len(code) != 27 {
		t.Fatalf("chatsfx cave len=%d, want 27 (hex=%s)", len(code), hex.EncodeToString(code))
	}
	// Verify corrupting cave marks describe as unknown
	corrupt := bytes.Clone(full)
	img, _ := parsePE(corrupt)
	va, _, _ := dgxPieceAt("chatsfx")
	off, _ := img.offset(va, 1)
	corrupt[off] ^= 0xFF
	if d, err := Describe(corrupt); err != nil || d["chatsfx"] != "unknown" {
		t.Errorf("corrupt cave: describe chatsfx %q, want unknown (%v)", d["chatsfx"], err)
	}
}

func TestChatSfxOnRealExe(t *testing.T) {
	orig := gameExe(t)
	full, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(full)
	if err != nil || d["chatsfx"] != "on" || d["fpslimit"] != "on" || d["dgx"] != "on" {
		t.Fatalf("real exe describe: chatsfx=%q fpslimit=%q dgx=%q err=%v", d["chatsfx"], d["fpslimit"], d["dgx"], err)
	}
}

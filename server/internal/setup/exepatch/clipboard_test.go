package exepatch

import (
	"encoding/hex"
	"testing"
)

func TestClipboard(t *testing.T) {
	code := clipboardCode()
	t.Logf("clipboard cave: %d bytes hex=%s", len(code), hex.EncodeToString(code))

	orig := SyntheticExe()
	got, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(got)
	if err != nil {
		t.Fatal(err)
	}
	if d["clipboard"] != "on" {
		t.Fatalf("clipboard = %q, want on", d["clipboard"])
	}
	d0, err := Describe(orig)
	if err != nil {
		t.Fatal(err)
	}
	if d0["clipboard"] != "as-shipped" {
		t.Fatalf("orig clipboard = %q, want as-shipped", d0["clipboard"])
	}
}

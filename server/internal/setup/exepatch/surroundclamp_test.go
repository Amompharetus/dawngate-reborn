package exepatch

import (
	"encoding/hex"
	"testing"
)

func TestSurroundClamp(t *testing.T) {
	code := surroundClampCode()
	t.Logf("surroundclamp cave: %d bytes hex=%s", len(code), hex.EncodeToString(code))

	orig := SyntheticExe()
	p, _, err := Patch(orig, modA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(p)
	if err != nil {
		t.Fatal(err)
	}
	if d["surroundclamp"] != "on" {
		t.Fatalf("surroundclamp = %q, want on", d["surroundclamp"])
	}
	d0, err := Describe(orig)
	if err != nil {
		t.Fatal(err)
	}
	if d0["surroundclamp"] != "as-shipped" {
		t.Fatalf("orig surroundclamp = %q, want as-shipped", d0["surroundclamp"])
	}
}

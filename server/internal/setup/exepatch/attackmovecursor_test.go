package exepatch

import (
	"bytes"
	"strings"
	"testing"
)

func TestAttackMoveCursor(t *testing.T) {
	orig := SyntheticExe()
	p, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noAmc, _, err := Patch(orig, modB, Options{NoAttackMoveCursor: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{
		{"untouched", orig, "as-shipped"},
		{"default", p, "on"},
		{"NoAttackMoveCursor", noAmc, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["attackmovecursor"] != c.want {
			t.Errorf("%s: describe attackmovecursor %q, want %q (%v)", c.name, d["attackmovecursor"], c.want, err)
		}
	}
	bad := bytes.Clone(orig)
	bad[synthOffset(amcSiteWorldClick)] = 0x90
	if _, _, err := Patch(bad, modB, Options{}); err == nil || !strings.Contains(err.Error(), "Attack Move on Cursor") {
		t.Errorf("foreign site: %v", err)
	}
}

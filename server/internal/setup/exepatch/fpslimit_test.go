package exepatch

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestFPSLimit(t *testing.T) {
	orig := SyntheticExe()
	p, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noFPS, _, err := Patch(orig, modB, Options{NoFPSLimit: true})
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
		{"NoFPSLimit", noFPS, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["fpslimit"] != c.want {
			t.Errorf("%s: describe fpslimit %q, want %q (%v)", c.name, d["fpslimit"], c.want, err)
		}
	}
	bad := bytes.Clone(orig)
	bad[synthOffset(fpsLimSite)] = 0x90
	if _, _, err := Patch(bad, modB, Options{}); err == nil || !strings.Contains(err.Error(), "Frame rate limit") {
		t.Errorf("foreign site: %v", err)
	}
	badWW := bytes.Clone(orig)
	badWW[synthOffset(wwisePostSite)] = 0x90
	if _, _, err := Patch(badWW, modB, Options{}); err == nil || !strings.Contains(err.Error(), "Frame rate limit") {
		t.Errorf("foreign wwise site: %v", err)
	}
	lay := buildFPSLimit()
	t.Logf("fpslimit cave: %d bytes (lim=+%#x save=+%#x fts=+%#x wwise=+%#x) hex=%s",
		len(lay.code), lay.limOff, lay.saveOff, lay.ftsOff, lay.wwiseOff, hex.EncodeToString(lay.code))
}

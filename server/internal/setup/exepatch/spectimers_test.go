package exepatch

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestSpecTimers(t *testing.T) {
	orig := SyntheticExe()
	p, summary, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noST, _, err := Patch(orig, modB, Options{NoSpecTimers: true})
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
		{"NoSpecTimers", noST, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["spectimers"] != c.want {
			t.Errorf("%s: describe spectimers %q, want %q (%v)", c.name, d["spectimers"], c.want, err)
		}
	}
	if !strings.Contains(summary, "spectator Parasite & camp timer fallback in GetAbilityDescription (cave at 0x01c852a0)") {
		t.Errorf("summary missing spectimers2 VA: %q", summary)
	}
	bad := bytes.Clone(orig)
	bad[synthOffset(specTimersCallSite)] = 0x90
	if _, _, err := Patch(bad, modB, Options{}); err == nil || !strings.Contains(err.Error(), "Global.GetAbilityDescription") {
		t.Errorf("foreign spectimers site: %v", err)
	}
	code, targetOff := specTimersBuild()
	t.Logf("spectimers2 cave: %d bytes (targetOff=+0x%x) hex=%s", len(code), targetOff, hex.EncodeToString(code))
}

func TestSpecTimersOnRealExe(t *testing.T) {
	orig := gameExe(t)
	patched, _, err := Patch(orig, modA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(patched)
	if err != nil || d["spectimers"] != "on" {
		t.Fatalf("real exe describe spectimers=%q err=%v", d["spectimers"], err)
	}
	// Verify the old (wrong) GetAbilityDescriptionAndRankUpText call site 0x004B13CA is untouched.
	img, err := parsePE(patched)
	if err != nil {
		t.Fatal(err)
	}
	oldSite, err := img.bytesAt(0x004B13CA, 5)
	if err != nil || !bytes.Equal(oldSite, mustHex("e8d1b91b00")) {
		t.Errorf("0x004B13CA bytes = %x (err=%v), want original e8d1b91b00", oldSite, err)
	}
}

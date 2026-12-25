package exepatch

import (
	"bytes"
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

// The rect compare that leaves a borderless match alone comes right after GetMonitorInfoA's result check, before the
// work-area clamp.
func TestSurroundClampLeavesTheWholeMonitor(t *testing.T) {
	code := surroundClampCode()
	monitor := bytes.Index(code, mustHex("8b463c3b4504"))
	clamp := bytes.Index(code, mustHex("8b4d1c2b4d14"))
	if monitor < 0 || clamp < 0 || monitor > clamp {
		t.Fatalf("whole-monitor check at %d, work-area clamp at %d", monitor, clamp)
	}
}

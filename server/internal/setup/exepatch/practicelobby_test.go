package exepatch

import "testing"

func TestPracticeLobby(t *testing.T) {
	orig := syntheticExe()
	mod := make([]byte, 128)
	mod[0] = 0xAA

	patched, summary, err := Patch(orig, mod, Options{})
	if err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	d, err := Describe(patched)
	if err != nil {
		t.Fatalf("Describe failed: %v", err)
	}
	if d["practicelobby"] != "on" {
		t.Fatalf("practicelobby = %q, want on (summary=%s)", d["practicelobby"], summary)
	}

	d0, err := Describe(orig)
	if err != nil {
		t.Fatalf("Describe(orig) failed: %v", err)
	}
	if d0["practicelobby"] != "as-shipped" {
		t.Fatalf("orig practicelobby = %q, want as-shipped", d0["practicelobby"])
	}

	off, _, err := Patch(orig, mod, Options{NoPracticeLobby: true})
	if err != nil {
		t.Fatalf("Patch(NoPracticeLobby) failed: %v", err)
	}
	dOff, err := Describe(off)
	if err != nil {
		t.Fatalf("Describe(NoPracticeLobby) failed: %v", err)
	}
	if dOff["practicelobby"] != "as-shipped" {
		t.Fatalf("NoPracticeLobby = %q, want as-shipped", dOff["practicelobby"])
	}
}

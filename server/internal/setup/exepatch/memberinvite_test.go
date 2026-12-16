package exepatch

import "testing"

func TestMemberInvite(t *testing.T) {
	orig := syntheticExe()
	mod := make([]byte, 128)
	mod[0] = 0x91
	patched, summary, err := Patch(orig, mod, Options{})
	if err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	d, err := Describe(patched)
	if err != nil {
		t.Fatalf("Describe failed: %v", err)
	}
	if d["memberinvite"] != "on" {
		t.Fatalf("memberinvite = %q, want on (summary=%s)", d["memberinvite"], summary)
	}
	d0, err := Describe(orig)
	if err != nil {
		t.Fatalf("Describe orig failed: %v", err)
	}
	if d0["memberinvite"] != "as-shipped" {
		t.Fatalf("orig memberinvite = %q, want as-shipped", d0["memberinvite"])
	}
	// Opt-out via NoMemberInvite
	off, _, err := Patch(orig, mod, Options{NoMemberInvite: true})
	if err != nil {
		t.Fatalf("Patch(NoMemberInvite) failed: %v", err)
	}
	dOff, err := Describe(off)
	if err != nil {
		t.Fatalf("Describe off failed: %v", err)
	}
	if dOff["memberinvite"] != "as-shipped" {
		t.Fatalf("NoMemberInvite = %q, want as-shipped", dOff["memberinvite"])
	}
}

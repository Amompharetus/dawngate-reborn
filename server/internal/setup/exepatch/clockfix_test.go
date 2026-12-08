package exepatch

import (
	"encoding/binary"
	"testing"
)

func TestClockFixCodeAndPatch(t *testing.T) {
	code := clockFixCode()
	va, room, err := dgxPieceAt("clockfix")
	if err != nil {
		t.Fatal(err)
	}
	if uint32(len(code)) > room {
		t.Fatalf("clockFixCode %d bytes exceeds room %d", len(code), room)
	}
	sites := clockFixSites()
	if len(sites) != 1 || sites[0].va != clockFixSite {
		t.Fatalf("unexpected sites: %+v", sites)
	}
	s := sites[0]
	if len(s.new) != len(s.orig) || s.new[0] != 0xE9 {
		t.Fatalf("bad jmp site bytes: %x", s.new)
	}
	rel := binary.LittleEndian.Uint32(s.new[1:5])
	if s.va+5+rel != va {
		t.Fatalf("jmp target 0x%08x != 0x%08x", s.va+5+rel, va)
	}

	orig := SyntheticExe()
	patched, _, err := Patch(orig, modA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(patched)
	if err != nil || d["clockfix"] != "on" {
		t.Fatalf("describe patched clockfix=%q err=%v", d["clockfix"], err)
	}
	off, _, err := Patch(orig, modA, Options{NoClockFix: true})
	if err != nil {
		t.Fatal(err)
	}
	dOff, err := Describe(off)
	if err != nil || dOff["clockfix"] != "as-shipped" {
		t.Fatalf("describe NoClockFix clockfix=%q err=%v", dOff["clockfix"], err)
	}
}

func TestClockFixOnRealExe(t *testing.T) {
	orig := gameExe(t)
	patched, _, err := Patch(orig, modA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(patched)
	if err != nil || d["clockfix"] != "on" || d["vanqbuff"] != "on" || d["pausefx"] != "on" || d["dgx"] != "on" {
		t.Fatalf("real exe describe: %+v err=%v", d, err)
	}
}

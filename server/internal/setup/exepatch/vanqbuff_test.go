package exepatch

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestVanqBuffCodeAndPatch(t *testing.T) {
	code := vanqBuffCode()
	va, room, err := dgxPieceAt("vanqbuff")
	if err != nil {
		t.Fatal(err)
	}
	if uint32(len(code)) > room {
		t.Fatalf("vanqBuffCode %d bytes exceeds room %d", len(code), room)
	}
	wantNeedle := vanqNeedleOr20()
	if !bytes.Equal(code[vanqNeedleOffset:], wantNeedle) {
		t.Fatalf("needle mismatch: got %x want %x", code[vanqNeedleOffset:], wantNeedle)
	}
	// Verify site call displacement targets va exactly.
	sites := vanqBuffSites()
	if len(sites) != 1 || sites[0].va != vanqBuffSite {
		t.Fatalf("unexpected sites: %+v", sites)
	}
	s := sites[0]
	if len(s.new) != len(s.orig) || s.new[0] != 0xE8 || s.new[5] != 0x90 {
		t.Fatalf("bad call site bytes: %x", s.new)
	}
	rel := binary.LittleEndian.Uint32(s.new[1:5])
	if s.va+5+rel != va {
		t.Fatalf("call target 0x%08x != 0x%08x", s.va+5+rel, va)
	}

	orig := SyntheticExe()
	patched, _, err := Patch(orig, modA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(patched)
	if err != nil || d["vanqbuff"] != "on" {
		t.Fatalf("describe patched vanqbuff=%q err=%v", d["vanqbuff"], err)
	}
	off, _, err := Patch(orig, modA, Options{NoVanqBuff: true})
	if err != nil {
		t.Fatal(err)
	}
	dOff, err := Describe(off)
	if err != nil || dOff["vanqbuff"] != "as-shipped" {
		t.Fatalf("describe NoVanqBuff vanqbuff=%q err=%v", dOff["vanqbuff"], err)
	}
}

func TestVanqBuffOnRealExe(t *testing.T) {
	orig := gameExe(t)
	patched, _, err := Patch(orig, modA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := Describe(patched)
	if err != nil || d["vanqbuff"] != "on" || d["pausefx"] != "on" || d["dgx"] != "on" {
		t.Fatalf("real exe describe: %+v err=%v", d, err)
	}
}

package exepatch

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestWardBush(t *testing.T) {
	orig := SyntheticExe()
	p, summary, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "ward placement circle turns green in grass (cave at 0x01c84800)") {
		t.Errorf("summary missing wardbush: %q", summary)
	}
	d, err := Describe(p)
	if err != nil || d["wardbush"] != "on" {
		t.Errorf("describe patched: %q %v", d["wardbush"], err)
	}
	dOrig, err := Describe(orig)
	if err != nil || dOrig["wardbush"] != "as-shipped" {
		t.Errorf("describe orig: %q %v", dOrig["wardbush"], err)
	}
	noW, _, err := Patch(orig, modB, Options{NoWardBush: true})
	if err != nil {
		t.Fatal(err)
	}
	dNoW, err := Describe(noW)
	if err != nil || dNoW["wardbush"] != "as-shipped" {
		t.Errorf("describe NoWardBush: %q %v", dNoW["wardbush"], err)
	}
	// Verify site 1 calls wardbush+0x00 and site 2 jumps to wardbush+wardCursorOff
	img, err := parsePE(p)
	if err != nil {
		t.Fatal(err)
	}
	va, _, err := dgxPieceAt("wardbush")
	if err != nil {
		t.Fatal(err)
	}
	s1, err := img.bytesAt(wardUpdateSite, 5)
	if err != nil {
		t.Fatal(err)
	}
	if s1[0] != 0xE8 || wardUpdateSite+5+binary.LittleEndian.Uint32(s1[1:]) != va {
		t.Errorf("site 1 mismatch: %x", s1)
	}
	s2, err := img.bytesAt(wardCursorSite, len(wardCursorOrig))
	if err != nil {
		t.Fatal(err)
	}
	if s2[0] != 0xE9 || wardCursorSite+5+binary.LittleEndian.Uint32(s2[1:]) != va+wardCursorOff {
		t.Errorf("site 2 mismatch: %x", s2)
	}
	// Verify embedded UTF-16LE cursor name
	wantName := wide(wardBushCursorName)
	gotName, err := img.bytesAt(va+wardNameOff, len(wantName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotName, wantName) {
		t.Errorf("embedded cursor name: %x, want %x", gotName, wantName)
	}
	// Corrupting one byte of the cave turns Describe into "unknown"
	corrupt := bytes.Clone(p)
	off, _ := img.offset(va, 1)
	corrupt[off] ^= 0xFF
	if dc, _ := Describe(corrupt); dc["wardbush"] != "unknown" {
		t.Errorf("describe corrupt: %q, want unknown", dc["wardbush"])
	}
}

package exepatch

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestResizeHold(t *testing.T) {
	orig := SyntheticExe()
	p, _, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	off, _, err := Patch(orig, modB, Options{NoResizeHold: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{{"untouched", orig, "as-shipped"}, {"patched", p, "on"}, {"NoResizeHold", off, "as-shipped"}} {
		if d, err := Describe(c.b); err != nil || d["resizehold"] != c.want {
			t.Errorf("%s: describe resizehold %q, want %q (%v)", c.name, d["resizehold"], c.want, err)
		}
	}
	// each site jumps to its own cave, and each cave's last jump goes back behind its site
	code, drop := resizeHoldCode()
	va, _, _ := dgxPieceAt("resizehold")
	rel := func(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
	sites := resizeHoldSites()
	for i, c := range []struct{ cave, end, resume uint32 }{
		{va, drop, resizeHoldTakeResume}, {va + drop, uint32(len(code)), resizeHoldDropResume},
	} {
		s := sites[i]
		if len(s.new) != len(s.orig) || s.va+uint32(len(s.orig)) != c.resume || s.va+5+rel(s.new[1:]) != c.cave {
			t.Errorf("site %d: % x", i, s.new)
		}
		if code[c.end-5] != 0xE9 || va+c.end+rel(code[c.end-4:]) != c.resume {
			t.Errorf("cave %d ends in % x", i, code[c.end-5:c.end])
		}
	}
	corrupt := bytes.Clone(p)
	img, _ := parsePE(corrupt)
	at, _ := img.offset(va, 1)
	corrupt[at] ^= 0xFF
	if d, err := Describe(corrupt); err != nil || d["resizehold"] != "unknown" {
		t.Errorf("corrupt cave: describe resizehold %q, want unknown (%v)", d["resizehold"], err)
	}
}

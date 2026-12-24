// Copyright (C) 2026 the Dawngate Reborn contributors.
// SPDX-License-Identifier: AGPL-3.0-only

package gameart

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// yearZero is AssetData/Binary/YearZero.CollectionItem.bin as release v1.1.8's AssetData.snap stores it.
const yearZero = "hQJ0BwAAAAIAAABSfLoRqFqVAlN+uhEAAAAAQAhY64hbNhAAEKhblQJUHSAI+GWVATtyAQAcFQn+xWwulRcBJQRAZhkwTFllYXJaZXJvLkF2YXRhckljb24AGQsscyEweDExYmE3ZTUzshcAEDQAVUkvAU0ccy9VbmxvY2sJVDhzL3RleHR1cmVzL3VpX2EFcyhfeWVhcjAuZGRzAA=="

type file struct {
	name  string
	data  []byte
	size  int
	flags uint32
}

func pack(t *testing.T, path string, files ...file) {
	t.Helper()
	le := binary.LittleEndian
	var data, index, names []byte
	for _, f := range files {
		x := make([]byte, 32)
		le.PutUint32(x, uint32(len(names)))
		le.PutUint32(x[4:], uint32(f.size))
		le.PutUint32(x[8:], uint32(len(f.data)))
		le.PutUint32(x[24:], uint32(32+len(data)))
		le.PutUint32(x[28:], f.flags)
		data, index, names = append(data, f.data...), append(index, x...), append(append(names, f.name...), 0)
	}
	head := make([]byte, 32)
	copy(head, "pans")
	le.PutUint32(head[8:], uint32(len(files)))
	le.PutUint32(head[12:], uint32(len(names)))
	if err := os.WriteFile(path, bytes.Join([][]byte{head, data, index, names}, nil), 0o644); err != nil {
		t.Fatal(err)
	}
}

// dds is a 4 x 4 picture of one colour, as DXT1 or 32-bit.
func dds(r, g, b byte, dxt bool) []byte {
	h := make([]byte, 128)
	copy(h, "DDS ")
	le := binary.LittleEndian
	le.PutUint32(h[12:], 4)
	le.PutUint32(h[16:], 4)
	if dxt {
		copy(h[84:], "DXT1")
		c := uint16(r>>3)<<11 | uint16(g>>2)<<5 | uint16(b>>3)
		return append(h, byte(c), byte(c>>8), 0, 0, 0, 0, 0, 0)
	}
	le.PutUint32(h[80:], 0x41)
	le.PutUint32(h[88:], 32)
	return append(h, bytes.Repeat([]byte{b, g, r, 0}, 16)...)
}

func TestPortraits(t *testing.T) {
	dir := t.TempDir()
	year, _ := base64.StdEncoding.DecodeString(yearZero)
	red, blue, green := dds(255, 0, 0, true), dds(0, 0, 255, false), dds(0, 255, 0, false)
	pack(t, filepath.Join(dir, "AssetData.snap"), file{"AssetData/Binary/YearZero.CollectionItem.bin", year, 261, 0})
	pack(t, filepath.Join(dir, "UI_Icons.snap"),
		file{"UI/Icons/Avatars/textures/ui_avatar_fish1.dds", red, len(red), 1},
		file{"UI/Icons/UnlockAvatars/textures/ui_avatar_year0.dds", blue, len(blue), 1},
		file{"UI/Icons/Avatars/textures/ui_avatar_miner.dds", red, len(red), 1})
	pack(t, filepath.Join(dir, "zz_More.snap"), file{"UI/Icons/Avatars/textures/ui_avatar_miner.dds", green, len(green), 1})
	os.WriteFile(filepath.Join(dir, "broken.snap"), []byte("pans, but not really one of them, only a text"), 0o644)
	p := New(dir)
	for _, c := range []struct {
		id      uint32
		item    string
		r, g, b uint32
	}{{0xE19AFE3B, "", 255, 0, 0}, {0x11ba7c52, "YearZero", 0, 0, 255}, {fnv1("ui_avatar_miner"), "", 0, 255, 0}} { // the last archive wins
		b, err := p.PNG(c.id, c.item)
		if err != nil {
			t.Fatal(c, err)
		}
		im, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if r, g, b, a := im.At(3, 3).RGBA(); r>>8 != c.r || g>>8 != c.g || b>>8 != c.b || a>>8 != 255 {
			t.Errorf("%+v: %d %d %d %d", c, r>>8, g>>8, b>>8, a>>8)
		}
	}
	for _, c := range []struct {
		id   uint32
		item string
	}{{0, ""}, {5, ""}, {5, "Nobody"}, {5, "../../secret"}} {
		if _, err := p.PNG(c.id, c.item); err == nil {
			t.Error("a picture for", c)
		}
	}
	if _, err := New(filepath.Join(dir, "none")).PNG(1, ""); err == nil {
		t.Error("a picture without a game")
	}
}

func FuzzUnsnap(f *testing.F) {
	year, _ := base64.StdEncoding.DecodeString(yearZero)
	f.Add(year, 261)
	f.Fuzz(func(t *testing.T, b []byte, n int) {
		if n >= 0 && n < 1<<20 {
			unsnap(b, n)
			decodeDDS(b)
		}
	})
}

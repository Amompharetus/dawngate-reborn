// Copyright (C) 2026 the Dawngate Reborn contributors.
// SPDX-License-Identifier: AGPL-3.0-only

// Package gameart reads player portraits from the installed game, so the launcher ships none of them. The .snap and
// .dds readers follow OpenDawngateServer's internal/setup/snap and internal/setup/dds, cut down to what a portrait
// needs. Only the archives' indexes and the one picture are read, never a whole archive.
package gameart

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const maxEntry = 4 << 20 // a portrait is under 100 KB

type entry struct {
	file         string
	offset       int64
	stored, size uint32
	raw          bool
}

// Portraits finds portraits in one game Data folder.
type Portraits struct {
	dir   string
	once  sync.Once
	byID  map[uint32]entry // the built-in ones: FNV-1 of the lower-cased file name, as the client numbers them
	files map[string]entry // lower-cased path
}

// New reads nothing yet.
func New(dataDir string) *Portraits { return &Portraits{dir: dataDir} }

// PNG is the picture of an avatar: item is the CollectionItem's name for one from the collection, else "".
func (p *Portraits) PNG(id uint32, item string) ([]byte, error) {
	p.once.Do(p.index)
	e, ok := p.byID[id]
	if item != "" {
		if e, ok = p.files["assetdata/binary/"+strings.ToLower(item)+".collectionitem.bin"]; !ok {
			return nil, os.ErrNotExist
		}
		b, err := e.read()
		if err != nil {
			return nil, err
		}
		ok = false
		for _, m := range texture.FindAll(b, -1) {
			if e, ok = p.files[strings.ToLower(strings.ReplaceAll(string(m), "\\", "/"))]; ok {
				break
			}
		}
	}
	if !ok {
		return nil, os.ErrNotExist
	}
	b, err := e.read()
	if err != nil {
		return nil, err
	}
	im, err := decodeDDS(b)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = png.Encode(&out, im)
	return out.Bytes(), err
}

var texture = regexp.MustCompile(`(?i)[\w/\\ .-]+\.dds`)

// index lists the pictures and collection items of every archive. The game takes an entry from the last archive by
// name that has it.
func (p *Portraits) index() {
	p.byID, p.files = map[uint32]entry{}, map[string]entry{}
	all, _ := filepath.Glob(filepath.Join(p.dir, "*.snap"))
	sort.Slice(all, func(a, b int) bool { return strings.ToLower(all[a]) < strings.ToLower(all[b]) })
	for _, f := range all {
		readIndex(f, func(name string, e entry) {
			name = strings.ToLower(name)
			dir, file := "", name
			if i := strings.LastIndexByte(name, '/'); i >= 0 {
				dir, file = name[:i], name[i+1:]
			}
			switch {
			case strings.HasSuffix(name, ".collectionitem.bin"):
				p.files[name] = e
			case strings.HasPrefix(dir, "ui/icons/") && strings.HasSuffix(name, ".dds"):
				p.files[name] = e
				if dir == "ui/icons/avatars/textures" {
					p.byID[fnv1(strings.TrimSuffix(file, ".dds"))] = e
				}
			}
		})
	}
}

func fnv1(s string) uint32 {
	h := uint32(2166136261)
	for i := range len(s) {
		h = h*16777619 ^ uint32(s[i])
	}
	return h
}

// readIndex: a 32-byte header ("pans", u16, u16, entry count, size of the names), the data, the index (32 bytes an
// entry) and the names, which end the file.
func readIndex(file string, each func(string, entry)) {
	f, err := os.Open(file)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	head := make([]byte, 32)
	if _, e := f.ReadAt(head, 0); err != nil || e != nil || string(head[:4]) != "pans" {
		return
	}
	le := binary.LittleEndian
	count, names := int64(le.Uint32(head[8:])), int64(le.Uint32(head[12:]))
	tail := count*32 + names
	at := st.Size() - tail
	if at < 32 || tail > 64<<20 {
		return
	}
	b := make([]byte, tail)
	if _, err := f.ReadAt(b, at); err != nil {
		return
	}
	table := b[count*32:]
	for i := range count {
		x := b[i*32:]
		n := int64(le.Uint32(x))
		if n >= names {
			return
		}
		end := bytes.IndexByte(table[n:], 0)
		e := entry{file, int64(le.Uint32(x[24:])), le.Uint32(x[8:]), le.Uint32(x[4:]), le.Uint32(x[28:])&1 != 0}
		if end < 0 || e.offset < 32 || e.offset+int64(e.stored) > at {
			return
		}
		each(string(table[n:n+int64(end)]), e)
	}
}

func (e entry) read() ([]byte, error) {
	if e.size > maxEntry || e.stored > maxEntry {
		return nil, errors.New("too large for a portrait")
	}
	f, err := os.Open(e.file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, e.stored)
	if _, err := f.ReadAt(b, e.offset); err != nil {
		return nil, err
	}
	if e.raw {
		return b, nil
	}
	return unsnap(b, int(e.size))
}

var errSnappy = errors.New("bad Snappy block")

// unsnap decompresses one raw Snappy block of size bytes.
func unsnap(src []byte, size int) ([]byte, error) {
	n, k := binary.Uvarint(src)
	if k <= 0 || n != uint64(size) {
		return nil, errSnappy
	}
	src = src[k:]
	out := make([]byte, 0, size)
	// take reads a little-endian number of k bytes
	take := func(k int) int {
		if len(src) < k {
			return -1
		}
		v := 0
		for i := k - 1; i >= 0; i-- {
			v = v<<8 | int(src[i])
		}
		src = src[k:]
		return v
	}
	for len(src) > 0 {
		tag := take(1)
		var ln, off int
		switch tag & 3 {
		case 0:
			if ln = tag >> 2; ln >= 60 {
				if ln = take(ln - 59); ln < 0 {
					return nil, errSnappy
				}
			}
			ln++
			if ln > len(src) || len(out)+ln > size {
				return nil, errSnappy
			}
			out, src = append(out, src[:ln]...), src[ln:]
			continue
		case 1:
			ln, off = tag>>2&7+4, take(1)
			if off >= 0 {
				off |= tag >> 5 << 8
			}
		case 2:
			ln, off = tag>>2+1, take(2)
		default:
			ln, off = tag>>2+1, take(4)
		}
		if off <= 0 || off > len(out) || len(out)+ln > size {
			return nil, errSnappy
		}
		for range ln { // an overlapping copy repeats itself
			out = append(out, out[len(out)-off])
		}
	}
	if len(out) != size {
		return nil, errSnappy
	}
	return out, nil
}

// decodeDDS reads the top picture of a DXT1, DXT5 or 32-bit .dds. Portraits have no use for transparency.
func decodeDDS(b []byte) (image.Image, error) {
	const head = 128
	if len(b) < head || string(b[:4]) != "DDS " {
		return nil, errors.New("not a .dds picture")
	}
	le := binary.LittleEndian
	h, w := int(le.Uint32(b[12:])), int(le.Uint32(b[16:]))
	if w <= 0 || h <= 0 || w > 1024 || h > 1024 {
		return nil, errors.New("bad picture size")
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	set := func(x, y int, r, g, b byte) {
		if x < w && y < h {
			copy(im.Pix[im.PixOffset(x, y):], []byte{r, g, b, 255})
		}
	}
	px := b[head:]
	if le.Uint32(b[80:])&0x40 != 0 && le.Uint32(b[88:]) == 32 {
		if len(px) < w*h*4 {
			return nil, errors.New("the picture is cut")
		}
		for i := range w * h {
			set(i%w, i/w, px[i*4+2], px[i*4+1], px[i*4])
		}
		return im, nil
	}
	block := map[string]int{"DXT1": 8, "DXT5": 16}[string(b[84:88])]
	if block == 0 || len(px) < (w+3)/4*((h+3)/4)*block {
		return nil, errors.New("this kind of .dds isn't read")
	}
	for y := 0; y < h; y += 4 {
		for x := 0; x < w; x += 4 {
			c := px[block-8 : block]
			px = px[block:]
			c0, c1 := le.Uint16(c), le.Uint16(c[2:])
			var p [4][3]int
			for i, v := range []uint16{c0, c1} {
				r, g, b := int(v>>11), int(v>>5&63), int(v&31)
				p[i] = [3]int{r<<3 | r>>2, g<<2 | g>>4, b<<3 | b>>2}
			}
			for i := range 3 {
				if c0 > c1 || block == 16 {
					p[2][i], p[3][i] = (2*p[0][i]+p[1][i])/3, (p[0][i]+2*p[1][i])/3
				} else {
					p[2][i] = (p[0][i] + p[1][i]) / 2
				}
			}
			bits := le.Uint32(c[4:])
			for i := range 16 {
				q := p[bits>>(2*i)&3]
				set(x+i&3, y+i>>2, byte(q[0]), byte(q[1]), byte(q[2]))
			}
		}
	}
	return im, nil
}

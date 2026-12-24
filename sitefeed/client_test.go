package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	imgpng "image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestClientCopy(t *testing.T) {
	f, _ := setup(t, 0, `[]`)
	f.Client = t.TempDir()
	// A wide picture, half of it transparent; and one that isn't a picture at all.
	big := image.NewNRGBA(image.Rect(0, 0, 3200, 600))
	for y := range 600 {
		for x := range 1600 {
			big.Set(x, y, color.NRGBA{200, 40, 20, 255})
		}
	}
	var b bytes.Buffer
	if err := imgpng.Encode(&b, big); err != nil {
		t.Fatal(err)
	}
	if err := f.writeBytes("img/1.png", b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := f.writeBytes("img/2.webp", []byte("RIFF....WEBP")); err != nil {
		t.Fatal(err)
	}
	c := f.clientFeed()
	if err := c.writeBytes("img/old.jpg", []byte("x")); err != nil {
		t.Fatal(err)
	}
	items := []item{{ID: "1", Image: "https://example.test/a.png"}, {ID: "2", Image: "https://example.test/b.webp"}, {ID: "3"}}
	if err := f.clientPatches(items, []string{"1.png", "2.webp", ""}); err != nil {
		t.Fatal(err)
	}
	_, v := read(t, c, "patches.json")
	got := v["items"].([]any)
	if got[0].(map[string]any)["image"] != "1.jpg" || got[1].(map[string]any)["image"] != nil || items[0].Image != "https://example.test/a.png" {
		t.Errorf("pictures: %v, site: %v", got, items[0])
	}
	p, err := os.Open(filepath.Join(c.Out, "img", "1.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	im, err := jpeg.Decode(p)
	if err != nil || im.Bounds().Dx() != 1600 || im.Bounds().Dy() != 300 {
		t.Fatalf("size: %v %v", im.Bounds(), err)
	}
	near := func(c color.Color, r, g, b int) bool {
		x, y, z, _ := c.RGBA()
		d := func(a uint32, w int) bool { e := int(a>>8) - w; return e > -8 && e < 8 }
		return d(x, r) && d(y, g) && d(z, b)
	}
	if !near(im.At(200, 150), 200, 40, 20) || !near(im.At(1200, 150), 19, 17, 16) {
		t.Errorf("colours: %v %v", im.At(200, 150), im.At(1200, 150))
	}
	if _, err := os.Stat(filepath.Join(c.Out, "img", "old.jpg")); err == nil {
		t.Error("the old picture stayed")
	}
	if err := f.doPatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := f.doCommunity(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, v := read(t, c, "community.json"); v["online"] != 88.0 {
		t.Errorf("community: %v", v)
	}
}

func TestEventCover(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef"
	size := 1600
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/guild-events/5/"+hash+".png" || r.Header.Get("Authorization") != "" {
			http.NotFound(w, r)
			return
		}
		_ = imgpng.Encode(w, image.NewNRGBA(image.Rect(0, 0, size, 40)))
	}))
	defer s.Close()
	run := func(h string) (string, int) {
		f, _ := setup(t, 0, `[]`)
		f.Client, f.CDN = t.TempDir(), s.URL
		evs := []event{{ID: "5"}, {ID: "6"}}
		got := f.withCovers(context.Background(), evs, map[string]string{"5": h, "6": h})
		files, _ := os.ReadDir(filepath.Join(f.Client, "covers", "img"))
		if evs[0].Image != "" || got[1].Image != "" {
			t.Errorf("only the client's copy of the next event has a cover: %v %v", evs, got)
		}
		return got[0].Image, len(files)
	}
	if name, n := run(hash); name != hash+".jpg" || n != 2 {
		t.Errorf("a big cover: %q, %d files", name, n)
	}
	size = 800
	if name, _ := run(hash); name != "" {
		t.Errorf("a small cover: %q", name)
	}
	for _, h := range []string{"", "../../etc/passwd", "fedcba9876543210fedcba9876543210"} {
		if name, n := run(h); name != "" || n != 0 {
			t.Errorf("cover %q: %q, %d files", h, name, n)
		}
	}
}

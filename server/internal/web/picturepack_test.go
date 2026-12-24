package web

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The pack holds the small files of both folders, reads back, and a damaged one is refused.
func TestPicturePack(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, n int) {
		if err := os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte("\n"), n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.png", 300)
	write("big.png", PackPictureMax+1)
	write("b.png", 7)
	h := &HTTP{ItemIcons: &ItemIcons{Dir: dir, Names: map[string]bool{"a.png": true, "gone.png": true}},
		ProfileArt: &ItemIcons{Dir: dir, Names: map[string]bool{"a.png": true, "b.png": true, "big.png": true}}}
	resp, _ := roundTrip(t, h, "GET /x/common/pictures.pack HTTP/1.1\r\n\r\n")
	head, body, _ := strings.Cut(resp, "\r\n\r\n")
	if !strings.HasPrefix(head, "HTTP/1.1 200 OK\r\n") {
		t.Fatal(head)
	}
	got, err := ReadPack([]byte(body))
	if err != nil || len(got) != 3 || len(got["itemicons/a.png"]) != 300 || len(got["profileart/a.png"]) != 300 || len(got["profileart/b.png"]) != 7 {
		t.Errorf("%d pictures, %v", len(got), err)
	}
	for _, bad := range []string{"", "GIF", body[:len(body)-1], PackMagic + "a", PackMagic + "a -1\n", PackMagic + "a 99999999\n", PackMagic + "a 3\nab"} {
		if _, err := ReadPack([]byte(bad)); err == nil {
			t.Errorf("%d bytes taken as a pack", len(bad))
		}
	}
	if n := PackName("/a/common/profileart/shaper_PC_Weaver.png"); n != "profileart/shaper_PC_Weaver.png" {
		t.Error(n)
	}
	if n := PackName("/a/common/profile.json"); n != "" {
		t.Error(n)
	}
}

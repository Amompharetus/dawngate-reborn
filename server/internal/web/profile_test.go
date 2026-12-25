package web

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Profile page's addresses: its two JSON files go to the history hook with their own kinds, its pictures are
// served from their folder only, and the page itself is a built-in.
func TestProfileServed(t *testing.T) {
	var kinds []string
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "role_1.png"), []byte("\x89PNG"), 0o644)
	h := &HTTP{ProfileArt: &ItemIcons{Dir: dir, Names: map[string]bool{"role_1.png": true}},
		History: func(kind string, q url.Values) (int, []byte) {
			kinds = append(kinds, kind+" "+q.Get("player"))
			return 200, []byte(`{}`)
		}}
	for _, p := range []string{ProfileJSONSuffix, ProfileGamesJSONSuffix, GamesJSONSuffix, ProfileTipsJSONSuffix} {
		roundTrip(t, h, "GET /a/1"+p+"?player=Al%20pha HTTP/1.1\r\n\r\n")
	}
	if got := strings.Join(kinds, ","); got != "profile Al pha,profilegames Al pha,games Al pha,profiletips Al pha" {
		t.Errorf("kinds %q", got)
	}
	resp, _ := roundTrip(t, h, "GET /a/1"+ProfileArtPart+"role_1.png HTTP/1.1\r\n\r\n")
	if !strings.HasPrefix(resp, "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\n") {
		t.Errorf("picture: %q", resp)
	}
	for _, p := range []string{"other.png", "..%2Frole_1.png", "sub/role_1.png", ""} {
		if resp, _ := roundTrip(t, h, "GET /a/1"+ProfileArtPart+p+" HTTP/1.1\r\n\r\n"); !strings.HasPrefix(resp, "HTTP/1.1 404 ") {
			t.Errorf("%q: %q", p, resp)
		}
	}
	resp, _ = roundTrip(t, &HTTP{}, "GET /"+webContentRoot+"/common/profile.html?embed=1&player=A HTTP/1.1\r\n\r\n")
	if !strings.HasPrefix(resp, "HTTP/1.1 200 OK\r\nContent-Type: text/html") {
		t.Errorf("the page: %q", resp[:min(len(resp), 80)])
	}
}

func TestIsPicturePath(t *testing.T) {
	for p, want := range map[string]bool{"/a/common/itemicons/Basic_Life.png": true, "/a/common/profileart/role_1.png": true,
		"/a/common/profileart/role_1.html": false, "/a/common/profileart/../x.png": false, "/a/common/profileart/": false,
		"/a/common/other/x.png": false, "/a/common/profileart/%2e%2e.png": false, "/evil.png": false} {
		if got := IsPicturePath(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}

// What the client's web view (EAWebKit, 2014) can run: no newer syntax or layout, no SVG, nothing from another host.
func TestProfilePage(t *testing.T) {
	page := string(ProfilePage())
	for _, s := range []string{"window.dgAsk", "window.dgProfile", "profile.json", "profilegames.json", "game.json", "profiletips.json", "kept=1"} {
		if !strings.Contains(page, s) {
			t.Errorf("the page lacks %q", s)
		}
	}
	for _, re := range []string{`=>`, `\blet\s`, `\bconst\s`, "`", `(?i)display:\s*(inline-)?(flex|grid)`, `(?i)<svg`, `\bfetch\(`,
		`Promise`, `https?://`, `(?i)<script[^>]+src`, `var\(--`, `innerHTML`, `\beval\(`} {
		if m := regexp.MustCompile(re).FindString(page); m != "" {
			t.Errorf("the page has %q", m)
		}
	}
}

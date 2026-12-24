package gamecontent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dawngate/server/internal/content"
	"dawngate/server/internal/setup/testgame"
)

// A cut is taken from its place in the sheet, one outside the sheet is an error, a large texture is halved to Max.
func TestSheetCut(t *testing.T) {
	px := make([]byte, 4*8*8)
	for i := 0; i < 64; i++ {
		px[4*i] = byte(i)
	}
	s := &sheet{w: 8, h: 8, px: px}
	w, h, got, err := s.cut(content.ProfileCut{X: 2, Y: 3, W: 2, H: 2})
	if err != nil || w != 2 || h != 2 || got[0] != 26 || got[4] != 27 || got[8] != 34 {
		t.Errorf("cut %dx%d %v, %v", w, h, got, err)
	}
	if _, _, _, err := s.cut(content.ProfileCut{X: 7, Y: 0, W: 2, H: 2}); err == nil {
		t.Error("a cut outside the sheet passed")
	}
	if w, h, got, err = s.cut(content.ProfileCut{Max: 4}); err != nil || w != 4 || h != 4 || len(got) != 4*16 {
		t.Errorf("halved %dx%d, %d bytes, %v", w, h, len(got), err)
	}
}

// Every cut's name is one of the page's pictures once, a plain PNG name.
func TestProfileCuts(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range content.ProfileCuts {
		if seen[c.File] || filepath.Base(c.File) != c.File || filepath.Ext(c.File) != ".png" || c.Src == "" {
			t.Errorf("%+v", c)
		}
		seen[c.File] = true
	}
}

// The pictures from the player's own copy, none twice (skipped without the game files).
func TestWriteProfileArtGame(t *testing.T) {
	game := testgame.Dir(t)
	c, err := Build(game)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "content.json")
	a, err := WriteProfileArt(game, file, c, false)
	if err != nil || a.Files < len(content.ProfileCuts) || a.Written != a.Files {
		t.Fatalf("%+v, %v", a, err)
	}
	if _, err := os.Stat(filepath.Join(content.ProfileArtDir(file), content.ProfileCuts[0].File)); err != nil {
		t.Error(err)
	}
	if a, err = WriteProfileArt(game, file, c, false); err != nil || a.Written != 0 {
		t.Errorf("a second run: %+v, %v", a, err)
	}
}

// The four roles as shaper select words them, every number filled in (skipped without the game files).
func TestRolesGame(t *testing.T) {
	c, err := Build(testgame.Dir(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Roles) != content.RoleCount || c.Roles[0].Name != "Gladiator" || c.Roles[3].Name != "Predator" {
		t.Fatalf("roles %+v", c.Roles)
	}
	for _, r := range c.Roles {
		if r.Short == "" || len(r.Gives) == 0 {
			t.Errorf("%s: %+v", r.Name, r)
		}
		for _, g := range r.Gives {
			for _, p := range g {
				if strings.ContainsAny(p.Text, "~<") || strings.TrimSpace(p.Text) == "" {
					t.Errorf("%s: %q", r.Name, p.Text)
				}
			}
		}
	}
}

package exepatch

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestGameOverMusic(t *testing.T) {
	orig := SyntheticExe()
	p, summary, err := Patch(orig, modB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	noGO, _, err := Patch(orig, modB, Options{NoGameOverMusic: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		b    []byte
		want string
	}{
		{"untouched", orig, "as-shipped"},
		{"default", p, "on"},
		{"NoGameOverMusic", noGO, "as-shipped"},
	} {
		if d, err := Describe(c.b); err != nil || d["gameovermusic"] != c.want {
			t.Errorf("%s: describe gameovermusic %q, want %q (%v)", c.name, d["gameovermusic"], c.want, err)
		}
	}
	if !strings.Contains(summary, "Dynamic Music Victory/Defeat stingers") {
		t.Errorf("summary missing gameovermusic: %q", summary)
	}
	bad := bytes.Clone(orig)
	bad[synthOffset(gameOverMusicSite)] = 0x90
	if _, _, err := Patch(bad, modB, Options{}); err == nil || !strings.Contains(err.Error(), "GameOverState::OnGameOver") {
		t.Errorf("foreign gameover site: %v", err)
	}
	code := gameOverMusicCode()
	t.Logf("gameovermusic cave: %d bytes hex=%s", len(code), hex.EncodeToString(code))
}

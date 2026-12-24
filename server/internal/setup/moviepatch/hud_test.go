package moviepatch

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"dawngate/server/internal/setup/snap"
	"dawngate/server/internal/setup/testgame"
)

// hudSynth is a made-up movie with one sprite per name, each the symbol of that name.
func hudSynth(names ...string) []byte {
	body := cat([]byte{0}, u16s(24<<8, 1), tag(69, []byte{8, 0, 0, 0}))
	syms := u16s(len(names))
	for i, n := range names {
		id := 10 + i
		body = append(body, tag(39, cat(u16s(id, 1), tag(26, cat([]byte{2}, u16s(1, 5))), tag(1, nil), tag(0, nil)))...)
		syms = cat(syms, u16s(id), []byte(n+"\x00"))
	}
	body = cat(body, tag(76, syms), tag(1, nil), tag(0, nil))
	return append(le.AppendUint32([]byte("CFX\x0c"), uint32(len(body)+8)), ZlibStored(body)...)
}

func TestHudTags(t *testing.T) {
	seen := map[string]bool{}
	for _, sp := range Hud {
		if seen[sp.Rel] {
			t.Errorf("%s: two specs write the same archive", sp.Rel)
		}
		seen[sp.Rel] = true
		var symbols []string
		for _, p := range sp.Parts() {
			symbols = append(symbols, p.Into...)
			// DefineSprite, DoABC "<class>", SymbolClass -> the class, PlaceObject3 at its depth, no name
			tags, err := tagsOf(p.Tags, 0, len(p.Tags))
			if err != nil || len(tags) != 4 || tags[3].end != len(p.Tags) {
				t.Fatalf("%s: %d tags, %v", p.Class, len(tags), err)
			}
			for i, code := range []int{39, 82, 76, 70} {
				if tags[i].code != code {
					t.Errorf("%s tag %d: code %d, want %d", p.Class, i, tags[i].code, code)
				}
			}
			name := strings.ToLower(p.Class)
			if d := p.Tags[tags[1].start:tags[1].end]; !bytes.HasPrefix(d, []byte("\x01\x00\x00\x00"+name+"\x00")) {
				t.Errorf("%s: DoABC not lazy and named %s", p.Class, name)
			}
			ps, err := pairs(p.Tags, tags[2].start, tags[2].end)
			if err != nil || len(ps) != 1 || ps[0] != (pair{p.CharID, p.Class}) {
				t.Errorf("%s: SymbolClass %+v, %v", p.Class, ps, err)
			}
			if d := int(le.Uint16(p.Tags[tags[3].start+2:])); d != p.Depth {
				t.Errorf("%s: placed at %d, the spec says %d", p.Class, d, p.Depth)
			}
			// every class reads the one settings file through HudKit
			if abc := p.Tags[tags[1].start:tags[1].end]; !bytes.Contains(abc, []byte("HUD/dghud.json")) {
				t.Errorf("%s: the ABC lacks the settings path", p.Class)
			}
		}
		once, err := sp.PatchMovie(hudSynth(symbols...))
		if err != nil {
			t.Fatalf("%s: %v", sp.Class, err)
		}
		checkPlaced(t, sp, once)
		if _, err := sp.PatchMovie(once); err == nil {
			t.Errorf("%s: patched twice without an error", sp.Class)
		}
		if len(symbols) > 0 {
			if _, err := sp.PatchMovie(hudSynth(symbols[1:]...)); err == nil {
				t.Errorf("%s: patched a movie without the symbol %s", sp.Class, symbols[0])
			}
		}
	}
	if len(HudBar.Extra) != 1 || HudBar.Extra[0].Name != HudSettingsPath || !bytes.HasPrefix(HudSettings, []byte("dawngate-hud\t1\n")) {
		t.Errorf("the bar's archive must carry the default settings file")
	}
}

// checkPlaced: every part's sprite is defined once, before its use, and placed once in each of its symbols (without
// Into: on the root), and the header's length grew with the body.
func checkPlaced(t *testing.T, sp Spec, movie []byte) {
	t.Helper()
	body := inflate(t, movie[8:])
	root, err := tagsOf(body, (5+4*int(body[0]>>3)+7)/8+4, len(body))
	if err != nil {
		t.Fatal(err)
	}
	symbols := map[string]int{}
	for _, q := range root {
		if q.code == 76 {
			ps, _ := pairs(body, q.start, q.end)
			for _, p := range ps {
				symbols[p.name] = p.id
			}
		}
	}
	placedIn := func(tags []tagPos, id int) (n int) {
		for _, q := range tags {
			if q.code == 70 && q.end-q.start >= 6 && int(le.Uint16(body[q.start+4:])) == id && body[q.start]&2 != 0 && body[q.start+1] == 0 {
				n++
			}
		}
		return n
	}
	for _, p := range sp.Parts() {
		want := map[int]bool{}
		for _, n := range p.Into {
			want[symbols[n]] = true
		}
		defined := false
		for _, q := range root {
			if q.code != 39 {
				continue
			}
			id := int(le.Uint16(body[q.start:]))
			if id == p.CharID {
				if defined {
					t.Errorf("%s: its sprite is there twice", p.Class)
				}
				defined = true
				continue
			}
			inner, err := tagsOf(body, q.start+4, q.end)
			if err != nil {
				t.Fatal(err)
			}
			n := placedIn(inner, p.CharID)
			if want[id] && (n != 1 || !defined) || !want[id] && n != 0 {
				t.Errorf("%s: %d placements in symbol %d (wanted: %v, sprite defined before: %v)", p.Class, n, id, want[id], defined)
			}
			delete(want, id)
		}
		if n := placedIn(root, p.CharID); (n == 1) != (len(p.Into) == 0) || len(want) > 0 || !defined {
			t.Errorf("%s: %d root placements, symbols left %v, defined %v", p.Class, n, want, defined)
		}
	}
}

// The player's own archives of build 854 (skipped without the game files).
func TestHudGame(t *testing.T) {
	for _, sp := range Hud {
		raw, err := os.ReadFile(testgame.Data(t, strings.TrimPrefix(sp.Source, "game/Data/")))
		if err != nil {
			t.Skip(err)
		}
		out, err := sp.Build(raw)
		if err != nil {
			t.Fatalf("%s: %v", sp.Rel, err)
		}
		a, err := snap.Parse(out)
		if err != nil {
			t.Fatal(err)
		}
		movie, err := a.Read(a.Entries[0])
		if err != nil {
			t.Fatal(err)
		}
		checkPlaced(t, sp, movie)
	}
}

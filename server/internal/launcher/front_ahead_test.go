package launcher

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"dawngate/server/internal/web"
)

func TestKeptKey(t *testing.T) {
	key := func(path, query string) (string, bool) {
		q, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		return keptKey("/x/1"+path, q)
	}
	a, asked := key(web.ProfileJSONSuffix, "player=Al+Pha&me=Al+Pha&type=all&r=3")
	if a == "" || !asked {
		t.Fatalf("%q %v", a, asked)
	}
	if b, asked := key(web.ProfileJSONSuffix, "player=al%20pha&me=Al%20Pha&type=all&kept=1&r=9"); b != a || asked {
		t.Errorf("the kept answer's key %q (asked %v), want %q", b, asked, a)
	}
	for _, q := range []string{"player=Al+Pha&me=Al+Pha&type=draft", "player=Al+Pha&me=Other&type=all"} {
		if b, _ := key(web.ProfileJSONSuffix, q); b == a {
			t.Errorf("%s has the same key", q)
		}
	}
	if b, _ := key(web.ProfileGamesJSONSuffix, "player=Al+Pha&me=Al+Pha&type=all"); b == a {
		t.Error("the matches have the numbers' key")
	}
	if b, asked := key(web.GameJSONSuffix, "id=1&kept=1"); b != "" || !asked {
		t.Errorf("a match: %q %v", b, asked)
	}
}

func TestAheadStateIsBounded(t *testing.T) {
	var a aheadState
	for i := range 3 * maxKept {
		a.put(strconv.Itoa(i), []byte("x"))
	}
	a.put("large", make([]byte, maxKeptLen+1))
	if n := len(a.files); n > maxKept || a.get("large") != nil {
		t.Errorf("%d answers kept, the large one %v", n, a.get("large") != nil)
	}
}

// The first home.json after a login gets the player's Profile: the page then has it without a request to the server.
func TestProfileAheadOfTime(t *testing.T) {
	data := t.TempDir()
	content := filepath.Join(data, "content.json")
	if err := os.WriteFile(content, []byte(`{"format":"dawngate-content-3","shapers":[],"items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(data, "profileart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "profileart", "role_1.png"), iconPNG(t, 64, 64, ""), 0o644); err != nil {
		t.Fatal(err)
	}
	f, _ := guardFront(t, func(*Front) *gameGuard { return nil }, "--content", content)
	s := f.current()
	get := func(path string) (int, string) {
		r, err := http.Get("http://" + frontLocal + ":" + strconv.Itoa(DefaultFrontPorts.HTTP) + "/battlegrounds_test/live/www/client/1/common/" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(raw)
	}
	const page = "profile.json?player=Nobody&me=Nobody&type=all"
	if code, _ := get(page + "&kept=1"); code != http.StatusNotFound {
		t.Errorf("nothing kept yet: %d", code)
	}
	s.ahead.put("/common/profile.json?me=nobody&player=nobody&type=all", []byte(`{"version":1}`))
	if code, body := get(page + "&kept=1&r=2"); code != http.StatusOK || body != `{"version":1}` {
		t.Errorf("the kept answer: %d %q", code, body)
	}
	if code, body := get(page + "&r=3"); code == http.StatusOK || !strings.Contains(body, "unknownPlayer") {
		t.Errorf("the server's own answer: %d %q", code, body)
	}
	if _, body := get(page + "&kept=1"); body != `{"version":1}` {
		t.Errorf("an error took the kept answer's place: %q", body)
	}
	get("home.json?x=1")
	if s.ahead.begun != "" {
		t.Error("begun without a login")
	}
	s.ahead.setPlayer("Nobody")
	get("home.json?x=2")
	time.Sleep(50 * time.Millisecond)
	s.ahead.mu.Lock()
	defer s.ahead.mu.Unlock()
	if s.ahead.begun != "Nobody" {
		t.Error("the home page's first request began nothing")
	}
}

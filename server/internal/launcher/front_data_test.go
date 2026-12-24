package launcher

import (
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The first look through the Profile on a public server: some 200 requests, six at a time, with the limits a public server
// has (30 new connections, then one a second). The small pictures come in one request, a large one is asked for once,
// and the gateway refuses nothing.
func TestProfileOnAPublicServer(t *testing.T) {
	data := t.TempDir()
	content := filepath.Join(data, "content.json")
	if err := os.WriteFile(content, []byte(`{"format":"dawngate-content-3","shapers":[],"items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	art := filepath.Join(data, "profileart")
	if err := os.Mkdir(art, 0o755); err != nil {
		t.Fatal(err)
	}
	const pictures, large = 150, 6
	small := iconPNG(t, 64, 64, "")
	for i := range pictures {
		raw := small
		if i < large { // not in the pack
			raw = append(append([]byte(nil), small...), make([]byte, 40<<10)...)
			rand.New(rand.NewSource(int64(i))).Read(raw[len(small):])
		}
		if err := os.WriteFile(filepath.Join(art, "p"+strconv.Itoa(i)+".png"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, logS := guardFront(t, func(*Front) *gameGuard { return nil }, "--limits", "on", "--content", content)
	s := f.current()

	base := "http://" + frontLocal + ":" + strconv.Itoa(DefaultFrontPorts.HTTP) + "/battlegrounds_test/live/www/client/1/common/"
	hc := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(path string) (int, string) {
		r, err := hc.Get(base + path)
		if err != nil {
			return 0, err.Error()
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(raw)
	}
	round := func() (bad int, took time.Duration) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		at, todo := time.Now(), make(chan string)
		for range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for p := range todo {
					code, body := get(p)
					ok := code == http.StatusOK && strings.HasPrefix(body, "\x89PNG")
					if strings.HasPrefix(p, "profile.json") {
						ok = strings.Contains(body, "unknownPlayer")
					}
					if !ok {
						mu.Lock()
						bad++
						mu.Unlock()
					}
				}
			}()
		}
		for i := range pictures {
			todo <- "profileart/p" + strconv.Itoa(i) + ".png?t=" + strconv.Itoa(i)
			if i%20 == 0 {
				todo <- "profile.json?player=Nobody&r=" + strconv.Itoa(i)
			}
		}
		close(todo)
		wg.Wait()
		return bad, time.Since(at)
	}
	for n := range 2 {
		bad, took := round()
		t.Logf("round %d: %d requests failed, %v", n+1, bad, took)
		if bad > 0 {
			t.Errorf("round %d: %d requests failed", n+1, bad)
		}
	}
	if len(f.pictures.files) != large || len(s.pack.files) != pictures-large {
		t.Errorf("%d pictures by themselves and %d in the pack, want %d and %d", len(f.pictures.files), len(s.pack.files), large, pictures-large)
	}
	for range 3 { // one the server lacks is asked of it once
		if code, _ := get("profileart/none.png"); code != http.StatusNotFound {
			t.Errorf("a missing picture: %d", code)
		}
	}
	if n := strings.Count(readLogs(t, logS), "profileart/none.png"); n != 1 {
		t.Errorf("the server heard of the missing picture %d times", n)
	}
	if strings.Contains(readLogs(t, logS), "limits: tunnel connection") {
		t.Error("the gateway refused a connection")
	}
	// the server gone: the page hears so, and has the pictures it had
	s.c.Close()
	if code, _ := get("profile.json?player=Nobody"); code != http.StatusServiceUnavailable {
		t.Errorf("without the server: %d, want 503", code)
	}
	if code, _ := get("profileart/p1.png"); code != http.StatusOK {
		t.Errorf("a kept large picture without the server: %d", code)
	}
	if code, _ := get("profileart/p99.png"); code != http.StatusOK {
		t.Errorf("a kept picture without the server: %d", code)
	}
}

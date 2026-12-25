package launcher

// The Profile page's data before the page asks for it. Its first look needs the player's numbers, the last matches, the
// small pictures and two or three large ones, and each step waited for the one before it. So once the player is in the
// main menu (the home page's first data request) the front gets them, one after the other, and keeps the answers: the
// page draws those at once (kept=1, never a request to the server) and asks the server for the current ones as before.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"dawngate/server/internal/web"
)

const (
	aheadAfter = 1500 * time.Millisecond // the menu's own first requests go first
	maxKept    = 64                      // answers a session keeps
	maxKeptLen = 512 << 10               // a larger answer isn't kept
)

// aheadState is a session's kept answers.
type aheadState struct {
	mu     sync.Mutex
	player string // the name of the last login
	begun  string // the player it was done for
	files  map[string][]byte
}

// keptKey is what a Profile request's answer is kept under, "" for any other request; asked is false when the page wants
// only the kept answer (kept=1).
func keptKey(path string, q url.Values) (key string, asked bool) {
	name := ""
	for _, s := range []string{web.ProfileJSONSuffix, web.ProfileGamesJSONSuffix} {
		if strings.HasSuffix(path, s) {
			name = s
		}
	}
	if name == "" {
		return "", true
	}
	asked = q.Get("kept") == ""
	q.Del("kept")
	q.Del("r") // the page's count of its requests
	return name + "?" + strings.ToLower(q.Encode()), asked
}

func (a *aheadState) get(key string) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.files[key]
}

func (a *aheadState) put(key string, body []byte) {
	if len(body) == 0 || len(body) > maxKeptLen {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.files == nil || (len(a.files) >= maxKept && a.files[key] == nil) {
		a.files = map[string][]byte{}
	}
	a.files[key] = body
}

// setPlayer notes who logs in.
func (a *aheadState) setPlayer(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.player = name
}

// aheadOnce begins the work at a player's first home.json; root is that request's path up to /common/.
func (f *Front) aheadOnce(s *frontSession, root string) {
	a := &s.ahead
	a.mu.Lock()
	name := a.player
	begin := name != "" && a.begun != name
	a.begun = name
	a.mu.Unlock()
	if begin {
		go f.fetchAhead(s, root, name)
	}
}

// aheadPicture is what a portrait's name may be (the server's word becomes part of a path).
var aheadPicture = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// fetchAhead gets a player's Profile. What fails is left to the page, which asks for it itself.
func (f *Front) fetchAhead(s *frontSession, root, name string) {
	select {
	case <-f.done:
		return
	case <-time.After(aheadAfter):
	}
	start := time.Now()
	var d struct {
		Shapers []struct{ Noun uint32 }
		Matches []struct{ Me struct{ Noun uint32 } }
		Pics    map[uint32]string
	}
	who := url.Values{"player": {name}, "me": {name}, "type": {"all"}}
	for _, suffix := range []string{web.ProfileJSONSuffix, web.ProfileGamesJSONSuffix} {
		if suffix == web.ProfileGamesJSONSuffix {
			who.Set("n", "5") // as the Overview asks
		}
		body, status, err := f.tunnelGet(s, suffix[1:]+"?"+who.Encode(), maxKeptLen, dataWait)
		if err != nil || status != http.StatusOK || json.Unmarshal(body, &d) != nil {
			return // no such player yet, or a server without the Profile
		}
		key, _ := keptKey(suffix, who)
		s.ahead.put(key, body)
	}
	f.packed(s, "") // the small pictures
	var large []string
	if len(d.Shapers) > 0 {
		large = append(large, "tall_"+d.Pics[d.Shapers[0].Noun])
	}
	if len(d.Matches) > 0 {
		large = append(large, "wide_"+d.Pics[d.Matches[0].Me.Noun])
	}
	for _, p := range large {
		key := s.b.Gateway() + root + web.ProfileArtPart + p + ".png"
		if strings.HasSuffix(p, "_") || !aheadPicture.MatchString(p) || f.pictures.get(key, f.Now()) != nil {
			continue
		}
		if body, status, err := f.tunnelGet(s, web.ProfileArtPart[1:]+p+".png", maxPicture-1, dataWait); err == nil && status == http.StatusOK && len(body) > 0 {
			f.pictures.put(key, body, f.Now())
		}
	}
	f.logf("the Profile of %s ready ahead of time (%s)", name, time.Since(start).Round(time.Millisecond))
}

package launcher

// The pages' small pictures (item icons, portraits, role icons) from the server in one request (web/picturepack.go): the
// first one a page asks for fetches the pack, the others wait for it, and all are answered from it. As with
// the item icons (front_icons.go) the game gets the front's own encoding of each picture. A server without a pack, or a
// picture that isn't in it: the picture is asked for by itself.

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"dawngate/server/internal/web"
)

const (
	packFetchTime = 60 * time.Second
	// packWait is how long a picture waits for the pack before it is asked for by itself.
	packWait = 15 * time.Second
	// packAgain is the pause after a pack that didn't come.
	packAgain = 30 * time.Second
)

// packState is a session's pack: files, once ready is closed.
type packState struct {
	mu     sync.Mutex
	ready  chan struct{} // nil: not asked for yet
	files  map[string][]byte
	failed time.Time // the last try that failed
}

// packed is a picture of the session's pack by its name in it (web.PackName), nil when it isn't there.
func (f *Front) packed(s *frontSession, name string) []byte {
	p := &s.pack
	p.mu.Lock()
	if p.ready == nil && f.Now().Sub(p.failed) > packAgain {
		p.ready = make(chan struct{})
		go f.fetchPack(s, p.ready)
	}
	ready := p.ready
	p.mu.Unlock()
	if ready == nil {
		return nil
	}
	t := time.NewTimer(packWait)
	defer t.Stop()
	select {
	case <-ready:
	case <-t.C:
		return nil
	case <-f.done:
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.files[name]
}

// fetchPack gets the session's pack, asking again when the stream isn't let in.
func (f *Front) fetchPack(s *frontSession, ready chan struct{}) {
	p := &s.pack
	var raw []byte
	var status int
	var err error
	for i := 0; ; i++ {
		raw, status, err = f.tunnelGet(s, web.PicturePackSuffix[1:], web.PackMax, packFetchTime)
		if err == nil || errors.Is(err, errIconTooLarge) || i == len(dataRetry) || !s.c.Up() {
			break
		}
		select {
		case <-f.done:
			i = len(dataRetry) - 1 // one last try, which the closed tunnel refuses
		case <-time.After(dataRetry[i]):
		}
	}
	files := map[string][]byte{}
	if err == nil && status == http.StatusOK {
		var got map[string][]byte
		if got, err = web.ReadPack(raw); err == nil {
			for name, b := range got {
				if clean, err := cleanPNG(b); err == nil {
					files[name] = clean
				}
			}
			f.logf("%d pictures for the pages from %s in one request (%d KB)", len(files), s.b.Tag, len(raw)>>10)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.files = files
	if err != nil {
		f.logf("the pages' pictures from %s in one request: %v (asked for one by one)", s.b.Tag, err)
		p.ready, p.failed = nil, f.Now()
	}
	close(ready)
}

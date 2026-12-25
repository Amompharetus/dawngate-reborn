package launcher

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"dawngate/server/internal/web"
)

// The pages' data (isServerData, the home page's news) from the current session's server. Every request is a connection
// of its own to the gateway, which limits an address's new ones. The small pictures come in one request (front_pack.go).
// For the rest, a stream that isn't let in is asked for again after a moment, a picture is fetched once a run, and when
// the server can't be reached the page hears that (503) rather than that the file doesn't exist.

const (
	dataWait       = 60 * time.Second // for the server's answer
	maxPicture     = 1 << 20          // a larger picture is passed on and not kept
	maxPictures    = 24 << 20         // the bytes kept: all item icons, portraits and the Profile's art are about 20 MB
	pictureKeepFor = 24 * time.Hour   // as the server's max-age
)

// dataRetry are the waits before a refused stream is asked for again.
var dataRetry = []time.Duration{300 * time.Millisecond, time.Second, 2 * time.Second, 3 * time.Second}

// pictureCache keeps the servers' answers for pictures by server and path (empty: the server has none).
type pictureCache struct {
	mu    sync.Mutex
	files map[string]keptPicture
	size  int
}

type keptPicture struct {
	body []byte
	at   time.Time
}

func (p *pictureCache) get(key string, now time.Time) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if k, ok := p.files[key]; ok && now.Sub(k.at) < pictureKeepFor {
		return k.body
	}
	return nil
}

func (p *pictureCache) put(key string, body []byte, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files == nil || p.size+len(body) > maxPictures {
		p.files, p.size = map[string]keptPicture{}, 0
	}
	p.size += len(body) - len(p.files[key].body)
	p.files[key] = keptPicture{body: body, at: now}
}

// serveData answers one GET for the pages' data.
func (f *Front) serveData(s *frontSession, c net.Conn, br *bufio.Reader) {
	req, err := http.ReadRequest(br)
	if err != nil {
		answerData(c, http.StatusBadRequest, "text/plain", nil, "")
		return
	}
	req.Body.Close()
	path, key := pathOf(req.URL.Path), ""
	if root, ok := strings.CutSuffix(path, web.HomeJSONSuffix); ok {
		f.aheadOnce(s, root)
	}
	kept, ask := keptKey(path, req.URL.Query())
	if !ask {
		if b := s.ahead.get(kept); b != nil {
			answerData(c, http.StatusOK, "application/json; charset=utf-8", b, "no-store")
		} else {
			answerData(c, http.StatusNotFound, "text/plain", nil, "no-store")
		}
		return
	}
	if req.Method == http.MethodGet && web.IsPicturePath(path) {
		if b := f.packed(s, web.PackName(path)); b != nil {
			answerData(c, http.StatusOK, "image/png", b, "public, max-age=86400")
			return
		}
		key = s.b.Gateway() + path
		if b := f.pictures.get(key, f.Now()); b != nil && len(b) == 0 {
			answerData(c, http.StatusNotFound, "text/plain", nil, "no-store")
			return
		} else if b != nil {
			answerData(c, http.StatusOK, "image/png", b, "public, max-age=86400")
			return
		}
	}
	var up net.Conn
	for i := 0; ; i++ {
		if up, err = s.c.OpenStream(s.serverPort(f, f.Ports.HTTP), tcpAddr(c.RemoteAddr())); err == nil {
			break
		}
		if i == len(dataRetry) || !s.c.Up() {
			f.logf("port %d: no stream to %s for %s (%v)", f.Ports.HTTP, s.b.Tag, path, err)
			answerData(c, http.StatusServiceUnavailable, "text/plain", nil, "no-store")
			return
		}
		select {
		case <-f.done:
			return
		case <-time.After(dataRetry[i]):
		}
	}
	defer up.Close()
	if !f.track(up, true) {
		return
	}
	defer f.track(up, false)
	up.SetDeadline(time.Now().Add(dataWait))
	c.SetDeadline(time.Now().Add(dataWait))
	// the request as the server reads it: its line and the page's own headers
	var out bytes.Buffer
	fmt.Fprintf(&out, "%s %s HTTP/1.1\r\n", req.Method, req.URL.RequestURI())
	fmt.Fprintf(&out, "Host: %s\r\n", req.Host)
	req.Header.Del("Connection")
	req.Header.Write(&out)
	out.WriteString("Connection: close\r\n\r\n")
	if _, err := up.Write(out.Bytes()); err != nil {
		answerData(c, http.StatusServiceUnavailable, "text/plain", nil, "no-store")
		return
	}
	if kept != "" { // passed on as it comes, and kept when it is whole
		var got bytes.Buffer
		if _, err := io.Copy(c, io.TeeReader(up, &got)); err == nil {
			if resp, err := http.ReadResponse(bufio.NewReader(&got), req); err == nil {
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err == nil && resp.StatusCode == http.StatusOK {
					s.ahead.put(kept, body)
				}
			}
		}
		return
	}
	if key == "" {
		io.Copy(c, up)
		return
	}
	// a picture: whole, then to the page, and kept when it is one
	var got bytes.Buffer
	n, err := io.Copy(&got, io.LimitReader(up, maxPicture))
	if n == 0 {
		answerData(c, http.StatusServiceUnavailable, "text/plain", nil, "no-store")
		return
	}
	raw := got.Bytes()
	if err == nil && n < maxPicture {
		if resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(raw)), req); err == nil {
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil && resp.StatusCode == http.StatusOK && len(body) > 0 {
				f.pictures.put(key, body, f.Now())
			} else if resp.StatusCode == http.StatusNotFound {
				f.pictures.put(key, []byte{}, f.Now()) // the page asks again, and the server needn't hear it
			}
		}
	}
	if _, err := c.Write(raw); err == nil && n == maxPicture {
		io.Copy(c, up)
	}
}

// answerData writes the front's own answer.
func answerData(c net.Conn, status int, ctype string, body []byte, cache string) {
	head := fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %d\r\n", status, http.StatusText(status), ctype, len(body))
	if cache != "" {
		head += "Cache-Control: " + cache + "\r\n"
	}
	c.SetWriteDeadline(time.Now().Add(dataWait))
	c.Write(append([]byte(head+"Connection: close\r\n\r\n"), body...))
}

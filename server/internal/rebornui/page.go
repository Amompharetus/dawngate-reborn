// Copyright (C) 2026 the OpenDawngateServer contributors (the page's guard and its long poll, from launcherpage.go).
// Changed for Dawngate Reborn, December 2026.
// SPDX-License-Identifier: AGPL-3.0-only

package rebornui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"dawngate/server/internal/rebornui/gameart"
)

// The launcher's page, served on this PC only and to the launcher's own window only: the exact Host, no request of
// another site, and this run's token (handed over in the URL's fragment) on every call.

const (
	pageAddr    = "127.0.0.1:17890" // fixed, so a second start finds the first
	tokenHeader = "X-Reborn-Launcher"
	marker      = "dawngate-reborn-launcher"
	pageCSP     = "default-src 'self'; img-src 'self'; style-src 'self'; font-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'"
)

//go:embed web
var webFiles embed.FS

type page struct {
	host, token string
	app         *App
	files       fs.FS
	art         *gameart.Portraits
	seen        atomic.Int64 // the last poll (unix seconds)
}

func (p *page) url() string { return "http://" + p.host + "/#t=" + p.token }

func servePage(app *App) (*page, error) {
	ln, err := net.Listen("tcp4", pageAddr)
	if err != nil {
		if ln, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			return nil, err
		}
	}
	b := make([]byte, 32)
	rand.Read(b)
	sub, _ := fs.Sub(webFiles, "web")
	p := &page{host: ln.Addr().String(), token: hex.EncodeToString(b), app: app, files: sub,
		art: gameart.New(filepath.Join(app.dir, filepath.FromSlash("Dawngate-Data/client/Dawngate/game/Data")))}
	p.seen.Store(time.Now().Unix())
	go (&http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}).Serve(ln)
	return p, nil
}

// focusRunning asks a launcher that runs already to come forward.
func focusRunning() bool {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Post("http://"+pageAddr+"/focus", "application/json", strings.NewReader("{}"))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	return resp.StatusCode == 200 && string(b) == marker
}

const gameFontDir = "Dawngate-Data/client/Dawngate/launcher/data/fonts"

var gameFonts = map[string]string{"/game/mason.ttf": "MasonSanAlt.ttf", "/game/mason-bold.ttf": "MasonSanAltBol.ttf"}

func (p *page) allowed(r *http.Request) bool {
	if r.Host != p.host || r.Header.Get("Service-Worker") != "" {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	o := r.Header.Get("Origin")
	return o == "" || o == "http://"+p.host
}

func jsonBody(r *http.Request) bool {
	t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && t == "application/json"
}

func (p *page) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", pageCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if !p.allowed(r) {
		http.Error(w, "refused", 403)
		return
	}
	switch {
	case r.URL.Path == "/focus":
		if r.Method != "POST" || !jsonBody(r) {
			http.Error(w, "refused", 405)
			return
		}
		p.app.win.show()
		io.WriteString(w, marker)
	case strings.HasPrefix(r.URL.Path, "/api/"):
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(tokenHeader)), []byte(p.token)) != 1 {
			http.Error(w, "refused", 403)
			return
		}
		if r.URL.Path == "/api/state" && r.Method == "GET" {
			p.state(w, r)
			return
		}
		if r.Method != "POST" || !jsonBody(r) {
			http.Error(w, "refused", 405)
			return
		}
		p.call(w, r)
	case r.Method != "GET":
		http.Error(w, "refused", 405)
	case strings.HasPrefix(r.URL.Path, "/img/"):
		p.image(w, r)
	case strings.HasPrefix(r.URL.Path, "/avatar/"):
		id, err := strconv.ParseUint(strings.TrimPrefix(r.URL.Path, "/avatar/"), 10, 32)
		var b []byte
		if err == nil {
			b, err = p.art.PNG(uint32(id), r.URL.Query().Get("item"))
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "image/png")
		h.Set("Cache-Control", "private, max-age=86400")
		w.Write(b)
	case gameFonts[r.URL.Path] != "":
		// the game's own typeface, from the player's installed game: it is commercial and never shipped
		b, err := os.ReadFile(filepath.Join(p.app.dir, filepath.FromSlash(gameFontDir), gameFonts[r.URL.Path]))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "font/ttf")
		w.Write(b)
	default:
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		b, err := fs.ReadFile(p.files, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		t := map[string]string{".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
			".ttf": "font/ttf", ".jpg": "image/jpeg", ".png": "image/png", ".webp": "image/webp", ".txt": "text/plain; charset=utf-8"}[filepath.Ext(name)]
		h.Set("Content-Type", t)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}
}

// state answers when the state differs from the one the page holds, else after 25 seconds.
func (p *page) state(w http.ResponseWriter, r *http.Request) {
	after, end := r.URL.Query().Get("after"), time.Now().Add(25*time.Second)
	for {
		p.seen.Store(time.Now().Unix())
		b, _ := json.Marshal(p.app.State())
		sum := sha256.Sum256(b)
		mark := hex.EncodeToString(sum[:8])
		if after != mark || time.Now().After(end) {
			w.Header().Set("X-State", mark)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Write(b)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(60 * time.Millisecond):
		}
	}
}

func (p *page) call(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Create   bool   `json:"create"`
		URL      string `json:"url"`
		What     string `json:"what"`
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if err == nil {
		err = json.Unmarshal(b, &q)
	}
	if err != nil {
		http.Error(w, "refused", 400)
		return
	}
	a := p.app
	if r.URL.Path == "/api/open" {
		a.logf("button: open %s", q.URL)
	} else {
		a.logf("button: %s", strings.TrimPrefix(r.URL.Path, "/api/"))
	}
	out := map[string]string{}
	switch r.URL.Path {
	case "/api/play":
		err = a.Play()
	case "/api/install":
		err = a.Install()
	case "/api/repair":
		err = a.Repair()
	case "/api/retry":
		if err = a.claim(phReady, phMissing, phInstall); err == nil {
			a.mu.Lock()
			a.busy = false
			a.mu.Unlock()
			go a.Start()
		}
	case "/api/signin":
		err = a.SignIn(q.Name, q.Password, q.Create)
	case "/api/rename":
		var name string
		name, err = a.Rename(q.Name)
		if err == nil {
			out["name"] = name
		}
	case "/api/password":
		err = a.ChangePassword(q.Password)
	case "/api/signout":
		err = a.SignOut()
	case "/api/classic":
		err = a.Classic()
	case "/api/open":
		err = openLink(a.run, q.URL)
	case "/api/folder":
		dir := a.dir
		if q.What == "logs" {
			dir = logDir(a.dir)
		}
		err = a.run.openPath(dir)
	case "/api/quit":
		go a.Close()
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		out["error"] = err.Error()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(out)
}

// openLink opens a web page in the player's own browser: https only.
func openLink(run runner, s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.ContainsAny(s, "\"\r\n\t ") {
		return errors.New("That link can't be opened.")
	}
	return run.openPath(u.String())
}

// image passes on a patch note's picture, by its place in the list: the page itself never loads from the network.
func (p *page) image(w http.ResponseWriter, r *http.Request) {
	i, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/img/"))
	ps := p.app.State().Patches
	if err != nil || i < 0 || i >= len(ps) || ps[i].Image == "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	b, _, err := p.app.net.get(ctx, ps[i].Image, 8<<20)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch t := http.DetectContentType(b); t {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		w.Header().Set("Content-Type", t)
		w.Write(b)
	default:
		http.NotFound(w, r)
	}
}

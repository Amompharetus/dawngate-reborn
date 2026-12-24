// Copyright (C) 2026 the Dawngate Reborn contributors.
// SPDX-License-Identifier: AGPL-3.0-only

package rebornui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// siteURL is the project's website: its news and live files.
const siteURL = "https://dawngatereborn.com"

// apiURL is the account and update service over https, as the program itself uses it.
var apiURL = siteURL + "/reborn-api"

const oldAPIHost = "72.60.164.124:42129" // the service without https, still in older ini files: apiURL replaces it

type client struct {
	http *http.Client
	base string // reborn_api of Dawngate Reborn.ini: where the program updates from
}

func newClient(base string) *client {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if u, err := url.Parse(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		base = apiURL
	} else if u.Scheme == "http" && u.Host == oldAPIHost && u.Path == "" {
		base = apiURL
	}
	return &client{base: base, http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || (via[0].URL.Scheme == "https" && r.URL.Scheme != "https") {
			return errors.New("redirect refused")
		}
		return nil
	}}}
}

func (c *client) get(ctx context.Context, u string, max int64) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "DawngateRebornLauncher/"+version)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err == nil && int64(len(b)) > max {
		err = errors.New("the answer is too big")
	}
	return b, resp.Header, err
}

func (c *client) getJSON(ctx context.Context, u string, v any) error {
	b, _, err := c.get(ctx, u, 2<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

type Manifest struct {
	Version string `json:"version"`
	Files   []struct {
		Path   string `json:"path"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
	Retired []string `json:"retired"`
}

func (c *client) manifest(ctx context.Context) (m Manifest, err error) {
	err = c.getJSON(ctx, c.base+"/api/manifest", &m)
	if err == nil && len(m.Files) == 0 {
		err = errors.New("the update list is empty")
	}
	return m, err
}

// target is where a file of the update list lives ("": not a path the program would take). The launcher only reads it.
func target(dir, data, rel string) string {
	rel = strings.ReplaceAll(rel, `\`, "/")
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, ":") || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return ""
	}
	if len(rel) > 14 && strings.EqualFold(rel[:14], "dawngate-data/") {
		return filepath.Join(data, filepath.FromSlash(rel[14:]))
	}
	return filepath.Join(dir, filepath.FromSlash(rel))
}

// outdated counts the files an update would change, and their size.
func outdated(dir, data string, m Manifest) (n int, total int64) {
	for _, f := range m.Files {
		if strings.EqualFold(f.Path, "DawngateReborn.exe") || strings.EqualFold(f.Path, "Start-Client.exe") {
			continue // the program's earlier names, for old installs
		}
		p := target(dir, data, f.Path)
		if p == "" {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.Size() == f.Size {
			if h, err := fileSHA(p); err == nil && strings.EqualFold(h, f.SHA256) {
				continue
			}
		}
		n++
		total += f.Size
	}
	for _, r := range m.Retired {
		if p := target(dir, data, r); p != "" && exists(p) {
			n++
		}
	}
	return n, total
}

// newLauncher says whether the update list has another launcher than the one in dir.
func newLauncher(dir string, m Manifest) bool {
	for _, f := range m.Files {
		if strings.EqualFold(f.Path, launcherExe) {
			h, err := fileSHA(filepath.Join(dir, launcherExe))
			return err == nil && !strings.EqualFold(h, f.SHA256)
		}
	}
	return false
}

func fileSHA(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ---- the account service (https only) ----

func (c *client) accountBase() string {
	if strings.HasPrefix(c.base, "https://") {
		return c.base
	}
	return apiURL
}

// secure says whether the account service answers over https.
func (c *client) secure(ctx context.Context) bool {
	var h struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
	}
	return strings.HasPrefix(c.accountBase(), "https://") && c.getJSON(ctx, c.accountBase()+"/api/health", &h) == nil && h.OK
}

type accountReply struct {
	OK    bool   `json:"ok"`
	Name  string `json:"name"`
	Token string `json:"token"`
	Error string `json:"error"`
}

func (c *client) account(call, token string, body any) (r accountReply, err error) {
	if !strings.HasPrefix(c.accountBase(), "https://") {
		return r, errInsecure
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", c.accountBase()+call, bytes.NewReader(b))
	if err != nil {
		return r, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "DawngateRebornLauncher/"+version)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return r, errors.New("The server did not answer. Try again in a moment.")
	}
	defer resp.Body.Close()
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&r)
	if resp.StatusCode/100 != 2 || r.Token == "" {
		if r.Error == "" {
			r.Error = fmt.Sprintf("The server refused this (HTTP %d).", resp.StatusCode)
		}
		return r, errors.New(r.Error)
	}
	return r, nil
}

// ---- the website's files (the contract with the landing page) ----

type Patch struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Date    string `json:"date"`
	Summary string `json:"summary"`
	Body    string `json:"body"`
	URL     string `json:"url"`
	Image   string `json:"image"`
}

type Lobby struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Region     string `json:"region"`
	Players    int    `json:"players"`
	Spectators int    `json:"spectators"`
	Private    bool   `json:"private"`
	Bots       bool   `json:"bots_enabled"`
}

type Match struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Region     string `json:"region"`
	State      string `json:"state"`
	Players    int    `json:"players"`
	Spectators int    `json:"spectators"`
	Bots       int    `json:"bots"`
	Elapsed    int    `json:"elapsed_sec"`
}

type Live struct {
	Updated string  `json:"updated"`
	Online  int     `json:"players_online"`
	Matches int     `json:"matches_running"`
	Queue   int     `json:"pvp_queue"`
	Lobbies []Lobby `json:"open_lobbies"`
	Running []Match `json:"running_games"`
}

type Event struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	Start string `json:"start"`
	End   string `json:"end"`
	Live  bool   `json:"live"`
	Place string `json:"place"`
	URL   string `json:"url"`
}

type Community struct {
	Updated string  `json:"updated"`
	Invite  string  `json:"invite"`
	Members int     `json:"members"`
	Online  int     `json:"online"`
	Events  []Event `json:"events"`
}

// Friend is one of the player's friends in the game.
type Friend struct {
	Name  string `json:"name"`
	State string `json:"state"` // online, lobby, playing, offline
	Kind  string `json:"kind"`
	Secs  int    `json:"secs"`
	// Shaper is who the friend plays, "Kensu"; empty when the server doesn't know it (yet).
	Shaper string `json:"shaper,omitempty"`
	Portrait
}

// Portrait names a player's portrait: the page asks for it at /avatar/<avatar>?item=<avatarItem>.
type Portrait struct {
	Avatar     uint32 `json:"avatar"`
	AvatarItem string `json:"avatarItem,omitempty"`
}

// refreshFriends asks for the signed-in player's friends. The account's token only ever goes to the https address.
func (a *App) refreshFriends(ctx context.Context) {
	acc := a.savedAccount()
	base := a.net.accountBase()
	if acc.Token == "" || !strings.HasPrefix(base, "https://") {
		return
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/friends", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+acc.Token)
	req.Header.Set("User-Agent", "DawngateRebornLauncher/"+version)
	resp, err := a.net.http.Do(req)
	if err != nil {
		return // keep what is shown
	}
	defer resp.Body.Close()
	var r struct {
		OK bool `json:"ok"`
		Portrait
		Friends []Friend `json:"friends"`
	}
	var show *[]Friend
	if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r) == nil && r.OK {
		l := append([]Friend{}, r.Friends[:min(len(r.Friends), 200)]...)
		show = &l
	}
	a.set(func(s *State) {
		if s.Account == acc.Account {
			s.Friends, s.Portrait = show, r.Portrait
		}
	})
}

const liveAge = 3 * time.Minute // older live data is not shown

func (a *App) refreshPatches(ctx context.Context) {
	var p struct {
		Items []Patch `json:"items"`
	}
	if a.net.getJSON(ctx, siteURL+"/data/patches.json", &p) != nil {
		return // keep what is shown
	}
	items := make([]Patch, 0, 20)
	for _, i := range p.Items {
		if strings.TrimSpace(i.Title) == "" || len(items) == 20 {
			continue
		}
		if !strings.HasPrefix(i.Image, siteURL+"/data/img/") {
			i.Image = ""
		}
		items = append(items, i)
	}
	a.set(func(s *State) { s.Patches = items })
}

func (a *App) refreshLive(ctx context.Context) {
	var l Live
	var show *Live
	if a.net.getJSON(ctx, siteURL+"/data/live.json", &l) == nil {
		if t, err := time.Parse(time.RFC3339, l.Updated); err == nil && time.Since(t) < liveAge {
			l.Lobbies, l.Running = l.Lobbies[:min(len(l.Lobbies), 30)], l.Running[:min(len(l.Running), 30)]
			show = &l
		}
	}
	a.set(func(s *State) { s.Live = show })
}

func (a *App) refreshCommunity(ctx context.Context) {
	var c Community
	if a.net.getJSON(ctx, siteURL+"/data/community.json", &c) == nil {
		c.Events = c.Events[:min(len(c.Events), 10)]
		a.set(func(s *State) { s.Comm = &c })
	}
}

func (a *App) refreshServer(ctx context.Context) {
	var h struct {
		Online bool `json:"online"`
	}
	st := "offline"
	if a.net.getJSON(ctx, a.net.base+"/api/status", &h) == nil && h.Online {
		st = "online"
	}
	a.set(func(s *State) { s.Server = st })
}

func (a *App) verifySavedAccount(ctx context.Context) {
	acc := a.savedAccount()
	base := a.net.accountBase()
	if acc.Token == "" || !strings.HasPrefix(base, "https://") {
		return
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/account/me", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+acc.Token)
	req.Header.Set("User-Agent", "DawngateRebornLauncher/"+version)
	resp, err := a.net.http.Do(req)
	if err != nil {
		return // offline: keep saved account
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		a.logf("saved account session expired (HTTP %d); clearing saved account", resp.StatusCode)
		_ = a.SignOut()
		return
	}
	if resp.StatusCode != http.StatusOK {
		return
	}
	var r struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&r) == nil && r.OK && r.Name != "" && r.Name != acc.Account {
		acc.Account = r.Name
		_ = a.keepAccount(acc)
		a.set(func(s *State) { s.Account = r.Name })
	}
}

// feeds keeps the news, the live games and the server's status fresh.
func (a *App) feeds() {
	for n := 0; ; n++ {
		if a.State().Phase == phInGame { // nothing in the background while the game runs
			n = -1
			select {
			case <-a.done:
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		// Fetch live games first so the side panel opens directly on the Games tab without flashing Friends.
		a.refreshLive(ctx)
		if n%10 == 0 {
			// Check HTTPS account availability so Create Account / Sign In works immediately on launch.
			sec := a.net.secure(ctx)
			a.set(func(s *State) { s.Secure = sec })
			if sec && n == 0 {
				a.verifySavedAccount(ctx)
			}
		}
		if n%2 == 0 {
			a.refreshServer(ctx)
		}
		a.refreshFriends(ctx)
		if n%10 == 0 {
			a.refreshPatches(ctx)
			a.refreshCommunity(ctx)
		}
		cancel()
		select {
		case <-a.done:
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// readIni reads "key = value" lines; # and ; begin comments.
func readIni(p string) map[string]string {
	m := map[string]string{}
	b, err := os.ReadFile(p)
	if err != nil {
		return m
	}
	for _, l := range strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok {
			m[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return m
}

// buildVersion is the installed release's name, from BUILD.txt.
func buildVersion(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "BUILD.txt"))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "release" {
			return f[1]
		}
	}
	return ""
}

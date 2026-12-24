// Command sitefeed writes the small JSON files that dawngatereborn.com and the launcher read:
//
//	live.json       players online, open lobbies and running matches, from the game server's /api/live
//	patches.json    the patch notes, from one Discord channel (text, announcement or forum)
//	community.json  Discord member counts and scheduled events
//
// and, in CLIENT_DIR, the client's home page's own copies of the last two (client.go).
//
// It runs on the game server's machine, because /api/live answers only there. It only reads: nothing is ever written to
// Discord or to the game server. When a source fails, the last good file stays and its "updated" time grows old, which
// tells the page and the launcher to hide it. Standard library only.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type config struct {
	Out, Site           string // the data folder, and the site's address for picture links
	Client              string // the client home page's news folder ("" = off)
	Live, Status        string // the game server's addresses ("" = off)
	Token, Channel      string // the Discord bot's token and the patch notes channel ("" = off)
	Invite              string
	API                 string // Discord's API; the tests replace it
	CDN                 string // Discord's pictures; the tests replace it
	Items               int
	liveEvery, disEvery time.Duration
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

var digits = regexp.MustCompile(`^\d{15,21}$`)

func load() (config, error) {
	c := config{
		Out: env("OUT_DIR", "data"), Client: env("CLIENT_DIR", ""), Site: strings.TrimRight(env("SITE_URL", "https://dawngatereborn.com"), "/"),
		Live: env("LIVE_URL", "http://127.0.0.1:42129/api/live"), Status: env("STATUS_URL", "http://127.0.0.1:42129/api/status"),
		Token: env("DISCORD_BOT_TOKEN", ""), Channel: env("DISCORD_PATCH_CHANNEL", ""), Invite: env("DISCORD_INVITE", ""),
		API: "https://discord.com/api/v10", CDN: "https://cdn.discordapp.com", Items: 20, liveEvery: 15 * time.Second, disEvery: 2 * time.Minute,
	}
	if c.Token != "" && !digits.MatchString(c.Channel) {
		return c, errors.New("DISCORD_PATCH_CHANNEL must be the channel's ID, digits only")
	}
	return c, nil
}

type feed struct {
	config
	cl    *http.Client
	state map[string]string // the last thing logged for each part, so a failure is logged once
	guild string
	forum bool
}

func newFeed(c config) *feed {
	return &feed{config: c, state: map[string]string{}, cl: &http.Client{Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (f *feed) note(part, s string) {
	if f.state[part] != s {
		f.state[part] = s
		log.Printf("%s: %s", part, s)
	}
}

// waitErr is Discord's "slow down" answer.
type waitErr time.Duration

func (w waitErr) Error() string { return "Discord asked us to wait " + time.Duration(w).String() }

// get reads JSON from u into v. The token goes only to Discord's API and never into an error.
func (f *feed) get(ctx context.Context, u string, auth bool, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return errors.New("bad address")
	}
	req.Header.Set("User-Agent", "DiscordBot ("+f.Site+", 1.0)")
	if auth {
		req.Header.Set("Authorization", "Bot "+f.Token)
	}
	res, err := f.cl.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("no answer: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("the answer broke off: %v", err)
	}
	switch res.StatusCode {
	case http.StatusOK:
		return json.Unmarshal(body, v)
	case http.StatusTooManyRequests:
		s, _ := strconv.ParseFloat(res.Header.Get("Retry-After"), 64)
		return waitErr(min(max(time.Duration(s*float64(time.Second)), time.Second), time.Hour))
	case http.StatusUnauthorized:
		return errors.New("401: Discord does not accept the bot token")
	case http.StatusForbidden:
		return errors.New("403: not allowed (Discord: the bot needs View Channel and Read Message History there; game server: run this on its own machine)")
	}
	return fmt.Errorf("answered %d", res.StatusCode)
}

// write replaces a file in one step, so a reader never sees half of it.
func (f *feed) write(name string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return f.writeBytes(name, append(b, '\n'))
}

func (f *feed) writeBytes(name string, b []byte) error {
	p := filepath.Join(f.Out, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// ---- live.json ----

// live is /api/live's answer without its "players" list: player names stay on the server.
type live struct {
	Updated        string  `json:"updated"`
	Version        string  `json:"version"`
	PlayersOnline  int     `json:"players_online"`
	MatchesRunning int     `json:"matches_running"`
	PvPQueue       int     `json:"pvp_queue"`
	OpenLobbies    []lobby `json:"open_lobbies"`
	RunningGames   []game  `json:"running_games"`
}

type lobby struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Region      string `json:"region"`
	Players     int    `json:"players"`
	Spectators  int    `json:"spectators"`
	Private     bool   `json:"private"`
	BotsEnabled bool   `json:"bots_enabled"`
}

type game struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Region     string `json:"region"`
	State      string `json:"state"`
	Players    int    `json:"players"`
	Spectators int    `json:"spectators"`
	Bots       int    `json:"bots"`
	ElapsedSec int    `json:"elapsed_sec"`
}

func (f *feed) doLive(ctx context.Context) error {
	var l live
	if err := f.get(ctx, f.Live, false, &l); err != nil {
		return err
	}
	var st struct {
		Version string `json:"version"`
	}
	if f.Status != "" && f.get(ctx, f.Status, false, &st) == nil {
		l.Version = st.Version
	}
	l.Updated = now()
	if l.OpenLobbies == nil {
		l.OpenLobbies = []lobby{}
	}
	if l.RunningGames == nil {
		l.RunningGames = []game{}
	}
	return f.write("live.json", l)
}

// ---- community.json ----

type event struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	Start string `json:"start"`
	End   string `json:"end"`
	Live  bool   `json:"live"`
	Place string `json:"place"`
	URL   string `json:"url"`
	Image string `json:"image,omitempty"` // the client's copy only: the event's cover, a file in covers/img
}

func (f *feed) doCommunity(ctx context.Context) error {
	out := struct {
		Updated string  `json:"updated"`
		Invite  string  `json:"invite"`
		Members int     `json:"members"`
		Online  int     `json:"online"`
		Events  []event `json:"events"`
	}{Updated: now(), Invite: f.Invite, Events: []event{}}
	if code := f.Invite[strings.LastIndex(f.Invite, "/")+1:]; code != "" {
		var inv struct {
			Members int `json:"approximate_member_count"`
			Online  int `json:"approximate_presence_count"`
		}
		if err := f.get(ctx, f.API+"/invites/"+url.PathEscape(code)+"?with_counts=true", false, &inv); err != nil {
			return err
		}
		out.Members, out.Online = inv.Members, inv.Online
	}
	if f.guild != "" {
		var evs []struct {
			ID, Name, Description string
			Image                 string // the cover picture's hash
			Start                 string `json:"scheduled_start_time"`
			End                   string `json:"scheduled_end_time"`
			Status                int
			Meta                  struct{ Location string } `json:"entity_metadata"`
		}
		if err := f.get(ctx, f.API+"/guilds/"+f.guild+"/scheduled-events", true, &evs); err != nil {
			return err
		}
		covers := map[string]string{}
		for _, e := range evs {
			if e.Status != 1 && e.Status != 2 {
				continue
			}
			link := "https://discord.com/events/" + f.guild + "/" + e.ID
			if f.Invite != "" {
				link = f.Invite + "?event=" + e.ID
			}
			out.Events = append(out.Events, event{e.ID, plain(clean(e.Name)), plain(clean(e.Description)), e.Start, e.End,
				e.Status == 2, plain(clean(e.Meta.Location)), link, ""})
			covers[e.ID] = e.Image
		}
		sortEvents(out.Events)
		if f.Client != "" {
			c := out
			c.Events = f.withCovers(ctx, out.Events, covers)
			if err := f.clientFeed().write("community.json", c); err != nil {
				return err
			}
		}
	} else if f.Client != "" {
		if err := f.clientFeed().write("community.json", out); err != nil {
			return err
		}
	}
	return f.write("community.json", out)
}

// ---- running ----

// loop runs do now and then every so often, and waits longer after failures or when Discord asks for it.
func (f *feed) loop(ctx context.Context, part string, every time.Duration, do func(context.Context) error) {
	fails := 0
	for {
		wait := every
		if err := do(ctx); err != nil {
			fails++
			f.note(part, "FAILED, the last file stays: "+err.Error())
			wait = min(every<<min(fails-1, 5), 15*time.Minute)
			var w waitErr
			if errors.As(err, &w) {
				wait = max(wait, time.Duration(w))
			}
		} else {
			fails = 0
			f.note(part, "ok")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func main() {
	once := flag.Bool("once", false, "read everything once, say how it went, and stop")
	flag.Parse()
	log.SetFlags(0)
	c, err := load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Each part has its own feed, so the two loops share nothing.
	l, d := newFeed(c), newFeed(c)
	discord := func(ctx context.Context) error {
		if c.Token != "" {
			if err := d.doPatches(ctx); err != nil {
				return fmt.Errorf("patch notes: %w", err)
			}
		}
		if c.Token != "" || c.Invite != "" {
			if err := d.doCommunity(ctx); err != nil {
				return fmt.Errorf("community: %w", err)
			}
		}
		return nil
	}
	if *once {
		bad := false
		for _, p := range []struct {
			name string
			do   func(context.Context) error
		}{{"game server", l.doLive}, {"discord", discord}} {
			if err := p.do(ctx); err != nil {
				bad = true
				log.Printf("%s: FAILED: %v", p.name, err)
			} else {
				log.Printf("%s: ok", p.name)
			}
		}
		if bad {
			os.Exit(1)
		}
		return
	}
	go l.loop(ctx, "game server", c.liveEvery, l.doLive)
	d.loop(ctx, "discord", c.disEvery, discord)
}

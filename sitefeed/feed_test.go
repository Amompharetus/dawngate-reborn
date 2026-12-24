package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const png = "\x89PNG\r\n\x1a\n0000"

func setup(t *testing.T, kind int, messages string) (*feed, *httptest.Server) {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bot secret-token" {
				w.WriteHeader(401)
				return
			}
			h(w, r)
		}
	}
	say := func(s string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, strings.ReplaceAll(s, "HOST", "http://"+r.Host))
		}
	}
	mux.HandleFunc("/api/channels/100000000000000001", auth(say(fmt.Sprintf(`{"guild_id":"900000000000000001","type":%d}`, kind))))
	mux.HandleFunc("/api/channels/100000000000000001/messages", auth(say(messages)))
	mux.HandleFunc("/api/pic.png", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to the picture host")
		}
		fmt.Fprint(w, png)
	})
	mux.HandleFunc("/api/guilds/900000000000000001/threads/active", auth(say(`{"threads":[{"id":"200000000000000002","name":"v1.1.8","parent_id":"100000000000000001"},{"id":"200000000000000003","name":"other","parent_id":"5"}]}`)))
	mux.HandleFunc("/api/channels/100000000000000001/threads/archived/public", auth(say(`{"threads":[{"id":"200000000000000001","name":"v1.1.7","parent_id":"100000000000000001"}]}`)))
	mux.HandleFunc("/api/channels/200000000000000002/messages/200000000000000002", auth(say(`{"id":"200000000000000002","content":"- New","timestamp":"2026-12-21T10:00:00Z"}`)))
	mux.HandleFunc("/api/channels/200000000000000001/messages/200000000000000001", auth(say(`{"id":"200000000000000001","content":"- Old","timestamp":"2026-12-20T10:00:00Z"}`)))
	mux.HandleFunc("/api/guilds/900000000000000001/scheduled-events", auth(say(`[{"id":"3","name":"Late","scheduled_start_time":"2026-12-28T01:00:00Z","status":1},{"id":"4","name":"Done","status":3},{"id":"5","name":"Game night","description":"Bring <@123> friends","scheduled_start_time":"2026-12-27T01:00:00Z","status":1}]`)))
	mux.HandleFunc("/api/invites/abc", say(`{"approximate_member_count":241,"approximate_presence_count":88}`))
	mux.HandleFunc("/live", say(`{"players_online":3,"matches_running":1,"pvp_queue":0,"players":["SecretName"],"open_lobbies":[{"name":"5v5","kind":"custom","players":4,"private":true}],"running_games":null}`))
	mux.HandleFunc("/status", say(`{"version":"v1.1.8"}`))
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return newFeed(config{Out: t.TempDir(), Site: "https://example.test", Live: s.URL + "/live", Status: s.URL + "/status", Token: "secret-token",
		Channel: "100000000000000001", Invite: "https://discord.gg/abc", API: s.URL + "/api", CDN: s.URL + "/cdn", Items: 20}), s
}

func read(t *testing.T, f *feed, name string) (string, map[string]any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.Out, name))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return string(b), v
}

func TestLiveDropsPlayerNames(t *testing.T) {
	f, _ := setup(t, 0, `[]`)
	if err := f.doLive(context.Background()); err != nil {
		t.Fatal(err)
	}
	s, v := read(t, f, "live.json")
	if strings.Contains(s, "SecretName") {
		t.Error("a player name got out")
	}
	if v["players_online"] != 3.0 || v["version"] != "v1.1.8" || len(v["open_lobbies"].([]any)) != 1 || v["running_games"] == nil {
		t.Errorf("live.json: %s", s)
	}
}

func TestChannel(t *testing.T) {
	f, s := setup(t, 5, `[
	 {"id":"4","type":0,"content":"Hotfix is live","timestamp":"2026-12-21T12:00:00Z","author":{"id":"1"}},
	 {"id":"9","type":6,"content":"","timestamp":"2026-12-20T10:05:00Z","author":{"id":"1"}},
	 {"id":"3","type":0,"content":"## Items\n- Resolve costs **1500**","timestamp":"2026-12-20T10:01:00Z","author":{"id":"1"}},
	 {"id":"2","type":0,"content":"@everyone\n# Patch v1.1.8 <:dawn:123>\n__Shapers__\n- Freia: axes hit harder <@!55>","timestamp":"2026-12-20T10:00:00Z","author":{"id":"1"},
	  "attachments":[{"id":"300000000000000001","url":"HOST/api/pic.png","content_type":"image/png","size":12}]}]`)
	ctx := context.Background()
	if err := f.doPatches(ctx); err != nil {
		t.Fatal(err)
	}
	b, v := read(t, f, "patches.json")
	items := v["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("want 2 notes (the long one joined): %s", b)
	}
	top, long := items[0].(map[string]any), items[1].(map[string]any)
	if top["title"] != "Hotfix is live" {
		t.Errorf("top: %v", top)
	}
	if long["title"] != "Patch v1.1.8" || long["body"] != "Shapers\n- Freia: axes hit harder\n## Items\n- Resolve costs **1500**" ||
		long["summary"] != "Shapers. Freia: axes hit harder. Items. Resolve costs 1500" {
		t.Errorf("long: %q", long)
	}
	if long["image"] != "https://example.test/data/img/300000000000000001.png" ||
		long["url"] != "https://discord.com/channels/900000000000000001/100000000000000001/2" {
		t.Errorf("links: %v", long)
	}
	if err := f.doCommunity(ctx); err != nil {
		t.Fatal(err)
	}
	b, v = read(t, f, "community.json")
	ev := v["events"].([]any)
	if v["members"] != 241.0 || len(ev) != 2 || ev[0].(map[string]any)["name"] != "Game night" || strings.Contains(b, "<@") {
		t.Errorf("community.json: %s", b)
	}
	// an outage keeps the file, and no error shows the token
	s.Close()
	err := f.doPatches(ctx)
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("outage: %v", err)
	}
	if after, _ := read(t, f, "patches.json"); !strings.Contains(after, "Hotfix") {
		t.Error("the last file was lost")
	}
}

func TestForum(t *testing.T) {
	f, _ := setup(t, 15, `[]`)
	if err := f.doPatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, v := read(t, f, "patches.json")
	items := v["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["title"] != "v1.1.8" {
		t.Errorf("forum: %s", b)
	}
}

func TestMissingIntentIsExplained(t *testing.T) {
	f, _ := setup(t, 0, `[{"id":"2","type":0,"content":"","timestamp":"2026-12-20T10:00:00Z","author":{"id":"1"}}]`)
	if err := f.doPatches(context.Background()); err == nil || !strings.Contains(err.Error(), "Message Content Intent") {
		t.Errorf("got %v", err)
	}
}

func TestText(t *testing.T) {
	if got := clean("||secret|| <t:1766300000:R> see <#12> <https://a.b/c>"); got != "secret "+time.Unix(1766300000, 0).UTC().Format("2 Jan 2006 15:04 UTC")+" see Discord https://a.b/c" {
		t.Errorf("clean: %q", got)
	}
	long := strings.Repeat("word ", 40)
	if title, body := split(long); len([]rune(title)) > 80 || body != long {
		t.Errorf("split: %q", title)
	}
}

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type item struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Date    string `json:"date"`
	Summary string `json:"summary"`
	Body    string `json:"body"`
	URL     string `json:"url"`
	Image   string `json:"image,omitempty"`
}

type attachment struct {
	ID, URL string
	Type    string `json:"content_type"`
	Size    int
}

type message struct {
	ID        string
	Type      int
	Content   string
	Timestamp time.Time
	Author    struct{ ID string }
	Files     []attachment `json:"attachments"`
	Embeds    []struct{ Title, Description string }
}

type thread struct {
	ID, Name string
	Parent   string `json:"parent_id"`
}

// joinWithin: Discord cuts long posts at 2,000 characters, so people post long notes as several messages in a row.
// Messages by one author this close together are one set of notes, unless the next one starts with a # heading.
const joinWithin = 10 * time.Minute

func (f *feed) doPatches(ctx context.Context) error {
	if f.guild == "" {
		var ch struct {
			Guild string `json:"guild_id"`
			Type  int
		}
		if err := f.get(ctx, f.API+"/channels/"+f.Channel, true, &ch); err != nil {
			return err
		}
		switch ch.Type {
		case 0, 5, 15: // text, announcement, forum
		default:
			return fmt.Errorf("the channel is not a text, announcement or forum channel")
		}
		f.guild, f.forum = ch.Guild, ch.Type == 15
	}
	var items []item
	var pics []attachment
	var err error
	if f.forum {
		items, pics, err = f.fromForum(ctx)
	} else {
		items, pics, err = f.fromChannel(ctx)
	}
	if err != nil {
		return err
	}
	keep, names := map[string]bool{}, make([]string, len(items))
	for i := range items {
		if name := f.picture(ctx, pics[i]); name != "" {
			names[i] = name
			items[i].Image = f.Site + "/data/img/" + name
			keep[name] = true
		}
	}
	if err := f.write("patches.json", map[string]any{"updated": now(), "items": items}); err != nil {
		return err
	}
	f.prune(keep)
	return f.clientPatches(items, names)
}

func (m message) text() string {
	parts := []string{m.Content}
	for _, e := range m.Embeds {
		if e.Description != "" && !strings.Contains(m.Content, "http") { // not a link's preview
			if e.Title != "" {
				parts = append(parts, "# "+e.Title)
			}
			parts = append(parts, e.Description)
		}
	}
	return clean(strings.Join(parts, "\n"))
}

func (f *feed) fromChannel(ctx context.Context) ([]item, []attachment, error) {
	var ms []message
	if err := f.get(ctx, f.API+"/channels/"+f.Channel+"/messages?limit=100", true, &ms); err != nil {
		return nil, nil, err
	}
	slices.SortFunc(ms, func(a, b message) int { return a.Timestamp.Compare(b.Timestamp) })
	type group struct {
		first, last message
		text        string
		pic         attachment
	}
	var gs []group
	real, blank := 0, 0
	for _, m := range ms {
		if m.Type != 0 { // joins, pins, replies
			continue
		}
		real++
		t := m.text()
		if t == "" && len(m.Files) == 0 {
			blank++
			continue
		}
		p := firstPicture(m.Files)
		if n := len(gs); n > 0 && gs[n-1].last.Author.ID == m.Author.ID && m.Timestamp.Sub(gs[n-1].last.Timestamp) <= joinWithin &&
			!strings.HasPrefix(t, "# ") {
			g := &gs[n-1]
			g.last, g.text = m, strings.TrimSpace(g.text+"\n"+t)
			if g.pic.URL == "" {
				g.pic = p
			}
			continue
		}
		gs = append(gs, group{m, m, t, p})
	}
	if real > 0 && blank == real {
		return nil, nil, fmt.Errorf("every message came back empty: turn on Message Content Intent on the bot's page in Discord's Developer Portal")
	}
	slices.Reverse(gs)
	items, pics := []item{}, []attachment{}
	for _, g := range gs {
		title, body := split(g.text)
		if title == "" || len(items) == f.Items {
			continue
		}
		items = append(items, f.item(g.first.ID, title, body, g.first.Timestamp, f.Channel+"/"+g.first.ID))
		pics = append(pics, g.pic)
	}
	return items, pics, nil
}

func (f *feed) fromForum(ctx context.Context) ([]item, []attachment, error) {
	var active, archived struct{ Threads []thread }
	if err := f.get(ctx, f.API+"/guilds/"+f.guild+"/threads/active", true, &active); err != nil {
		return nil, nil, err
	}
	if err := f.get(ctx, f.API+"/channels/"+f.Channel+"/threads/archived/public?limit=50", true, &archived); err != nil {
		return nil, nil, err
	}
	ts := slices.DeleteFunc(append(active.Threads, archived.Threads...), func(t thread) bool { return t.Parent != f.Channel })
	slices.SortFunc(ts, func(a, b thread) int { return -idCompare(a.ID, b.ID) })
	items, pics := []item{}, []attachment{}
	for _, t := range ts {
		if len(items) == f.Items {
			break
		}
		var m message // a forum post's first message has the post's own ID
		if err := f.get(ctx, f.API+"/channels/"+t.ID+"/messages/"+t.ID, true, &m); err != nil {
			if strings.Contains(err.Error(), "404") { // the first message was deleted
				continue
			}
			return nil, nil, err
		}
		items = append(items, f.item(t.ID, plain(clean(t.Name)), m.text(), m.Timestamp, t.ID))
		pics = append(pics, firstPicture(m.Files))
	}
	return items, pics, nil
}

func (f *feed) item(id, title, body string, at time.Time, path string) item {
	return item{ID: id, Title: title, Date: at.UTC().Format(time.RFC3339), Summary: cut(plain(body), 239), Body: body,
		URL: "https://discord.com/channels/" + f.guild + "/" + path}
}

func idCompare(a, b string) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}

func sortEvents(e []event) {
	slices.SortFunc(e, func(a, b event) int {
		if a.Live != b.Live {
			if a.Live {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Start, b.Start)
	})
}

// ---- pictures: copied to the site, because Discord's own links stop working after a day ----

const maxPicture = 8 << 20

var pictureExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}

func firstPicture(as []attachment) attachment {
	for _, a := range as {
		t, _, _ := strings.Cut(a.Type, ";")
		if pictureExt[t] != "" && a.Size <= maxPicture && digits.MatchString(a.ID) {
			a.Type = t
			return a
		}
	}
	return attachment{}
}

func (f *feed) picture(ctx context.Context, a attachment) string {
	u, err := url.Parse(a.URL)
	if a.URL == "" || err != nil || !(u.Scheme == "https" && (u.Host == "cdn.discordapp.com" || u.Host == "media.discordapp.net") || strings.HasPrefix(a.URL, f.API) || strings.HasPrefix(a.URL, f.CDN+"/")) {
		return ""
	}
	name := a.ID + pictureExt[a.Type]
	if _, err := os.Stat(filepath.Join(f.Out, "img", name)); err == nil {
		return name
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return ""
	}
	res, err := f.cl.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxPicture+1))
	if err != nil || res.StatusCode != http.StatusOK || len(b) > maxPicture || http.DetectContentType(b) != a.Type {
		return ""
	}
	if f.writeBytes("img/"+name, b) != nil {
		return ""
	}
	return name
}

// ---- text ----

var (
	mention   = regexp.MustCompile(`<@[!&]?\d+>|@everyone|@here|<a?:\w+:\d+>`)
	channel   = regexp.MustCompile(`<#\d+>`)
	command   = regexp.MustCompile(`</([^:>]+):\d+>`)
	stamp     = regexp.MustCompile(`<t:(-?\d{1,12})(?::[a-zA-Z])?>`)
	quietLink = regexp.MustCompile(`<(https?://[^>\s]+)>`)
	marks     = regexp.MustCompile(`\*\*|__|~~|\|\||` + "```\\w*")
	link      = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	lead      = regexp.MustCompile(`^(?:#{1,4}|-#|>+|[-*•]|\d+\.)\s+`)
	spaces    = regexp.MustCompile(`[ \t]{2,}`)
	gaps      = regexp.MustCompile(`\n{3,}`)
)

// clean turns a Discord message into simple Markdown: headings, bold, italic, lists and links stay; mentions, custom
// emoji, spoilers, underlines, quotes and code fences go. Member and channel names are never looked up.
func clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = mention.ReplaceAllString(s, "")
	s = channel.ReplaceAllString(s, "Discord")
	s = command.ReplaceAllString(s, "/$1")
	s = quietLink.ReplaceAllString(s, "$1")
	s = stamp.ReplaceAllStringFunc(s, func(t string) string {
		n, _ := strconv.ParseInt(stamp.FindStringSubmatch(t)[1], 10, 64)
		return time.Unix(n, 0).UTC().Format("2 Jan 2006 15:04 UTC")
	})
	s = strings.NewReplacer("***", "**", "__", "", "~~", "", "||", "", "```", "").Replace(s)
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\u200d' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimSpace(spaces.ReplaceAllString(l, " "))
		for _, p := range []string{"-# ", ">>> ", "> "} {
			l = strings.TrimPrefix(l, p)
		}
		lines[i] = l
	}
	return strings.TrimSpace(gaps.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// plain is a text without any Markdown, on one line.
func plain(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = lead.ReplaceAllString(strings.TrimSpace(l), "")
		l = link.ReplaceAllString(marks.ReplaceAllString(l, ""), "$1")
		l = strings.TrimSpace(strings.ReplaceAll(strings.Trim(l, "*_ "), "`", ""))
		if l == "" {
			continue
		}
		if n := len(out); n > 0 && !strings.ContainsAny(out[n-1][len(out[n-1])-1:], ".!?:;,") {
			out[n-1] += "."
		}
		out = append(out, l)
	}
	return strings.Join(out, " ")
}

// split takes the first line as the title. A long first line is a sentence, not a title: the title is then its start
// and the body keeps all of it.
func split(s string) (title, body string) {
	first, rest, _ := strings.Cut(s, "\n")
	title = strings.TrimSuffix(plain(first), ":")
	if utf8.RuneCountInString(title) > 90 {
		return cut(title, 80), s
	}
	return title, strings.TrimSpace(rest)
}

// cut shortens s to at most n characters, at a word.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	t := string(r[:n-1])
	if i := strings.LastIndexByte(t, ' '); i > len(t)/2 {
		t = t[:i]
	}
	return strings.TrimRight(t, " .,;:") + "…"
}

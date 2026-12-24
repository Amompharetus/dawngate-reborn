// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package guides

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Build codes: a guide packed into one line players can paste in Discord.
//
//	DGB1-<Shaper>-<Role>-<section>-<section>...
//	section = <URL-escaped title, "-" escaped too>.<items, 2 base-36 digits each: the item's place in the list>
//	then, optional, in any order: !S<priority, e.g. EWQ>  !L<the 18-letter level order, Guide.Levels>
//	("!" is always escaped in a title, so these never read as a section)
//
// The list is the shop's item list in the order of dgitems.json (spells left out), the same list the classes
// read, so a code made in the client and one made here agree. A code carries no notes, tips or description.

// EncodeCode packs g. order is the item list.
func EncodeCode(g Guide, order []string) (string, error) {
	pos := map[string]int{}
	for i, id := range order {
		pos[id] = i
	}
	var b strings.Builder
	b.WriteString("DGB1-" + g.Shaper + "-" + g.Role)
	for _, s := range g.Sections {
		b.WriteString("-" + strings.ReplaceAll(url.PathEscape(s.Title), "-", "%2D") + ".")
		for _, it := range s.Items {
			n, ok := pos[it.ID]
			if !ok || n >= 36*36 {
				return "", errors.New("item not in the list")
			}
			d := strconv.FormatInt(int64(n), 36)
			if len(d) < 2 {
				d = "0" + d
			}
			b.WriteString(d)
		}
	}
	if len(g.Skill) == 3 {
		b.WriteString("-!S" + strings.Join(g.Skill, ""))
	}
	if g.Levels != "" {
		b.WriteString("-!L" + g.Levels)
	}
	return b.String(), nil
}

// DecodeCode unpacks a code into a guide (title "Imported build", private), checking every item.
func DecodeCode(code string, order []string) (Guide, error) {
	p := strings.Split(strings.TrimSpace(code), "-")
	if len(p) < 4 || p[0] != "DGB1" {
		return Guide{}, errors.New("not a Dawngate build code")
	}
	g := Guide{Shaper: p[1], Role: p[2], Title: "Imported build", Vis: Private}
	for _, s := range p[3:] {
		if v, ok := strings.CutPrefix(s, "!S"); ok {
			if len(v) != 3 {
				return Guide{}, errors.New("broken skill priority")
			}
			g.Skill = []string{v[0:1], v[1:2], v[2:3]}
			continue
		}
		if v, ok := strings.CutPrefix(s, "!L"); ok {
			if err := ValidLevels(v); err != nil {
				return Guide{}, err
			}
			g.Levels = v
			continue
		}
		t, items, ok := strings.Cut(s, ".")
		if !ok || len(items)%2 != 0 {
			return Guide{}, errors.New("broken section")
		}
		title, err := url.PathUnescape(t)
		if err != nil {
			return Guide{}, errors.New("broken section title")
		}
		sec := Section{Title: title}
		for i := 0; i < len(items); i += 2 {
			n, err := strconv.ParseInt(items[i:i+2], 36, 32)
			if err != nil || int(n) >= len(order) {
				return Guide{}, errors.New("unknown item in code")
			}
			sec.Items = append(sec.Items, Item{ID: order[n]})
		}
		g.Sections = append(g.Sections, sec)
	}
	return g, nil
}

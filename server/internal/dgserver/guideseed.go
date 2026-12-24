// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package dgserver

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"dawngate/server/internal/guides"
	"dawngate/server/internal/logging"
	"dawngate/server/internal/store"
)

// The project's own guides (Decade's text guides, re/scripts/guide_seed.py): one public guide per Shaper and role,
// which the shop's Guides tab and the Collection list from the first start on.
//
//go:embed guideseed/decade.json
var decadeGuides []byte

// settingGuidesSeeded lists the seed guides already added ("Shaper/Role/Title", one a line), so a seed guide its
// author deleted or changed doesn't come back at the next start.
const settingGuidesSeeded = "guides.seeded"

// seedGuides adds the seed guides (--guides-seed: "" the project's, "-" none, else a JSON file of the same form) as
// public guides of the persona --guides-seed-author names, once each. They go into the store as any saved guide and
// are returned for the service's Load. A seed guide the catalog doesn't know an item or spell of keeps the rest; one
// that doesn't validate is skipped. Without the author's persona nothing is added (it is tried again at every start).
func seedGuides(cfg config, gs *guides.Service, cat *guides.ListCatalog, st *store.Store, loaded []guides.Loaded,
	personaID func(string) (int64, bool), now time.Time, log *logging.Log) []guides.Loaded {
	if cfg.guidesSeed == "-" {
		return nil
	}
	data := decadeGuides
	if cfg.guidesSeed != "" {
		b, err := os.ReadFile(cfg.guidesSeed)
		if err != nil {
			log.Logf("stub", "guides: seed: %v", err)
			return nil
		}
		data = b
	}
	var seed []guides.Guide
	if err := json.Unmarshal(data, &seed); err != nil {
		log.Logf("stub", "guides: seed: %v", err)
		return nil
	}
	author := strings.TrimSpace(cfg.guidesSeedAuthor)
	if author == "" {
		author = "Decade"
	}
	owner, ok := personaID(author)
	if !ok {
		log.Logf("stub", "guides: seed: no persona %q yet, %d seed guides wait for it (--guides-seed-author)", author, len(seed))
		return nil
	}
	done := map[string]bool{}
	if st != nil {
		if v, _, found, err := st.Setting(settingGuidesSeeded); err == nil && found {
			for _, k := range strings.Split(v, "\n") {
				done[k] = true
			}
		}
	}
	next := 0
	for _, l := range loaded {
		var n int
		if _, err := fmt.Sscanf(l.Guide.ID, "g%d", &n); err == nil && n > next {
			next = n
		}
		if l.Owner == owner {
			done[seedKey(l.Guide)] = true // the author's own guide of that name stays as it is
		}
	}
	var out []guides.Loaded
	added := 0
	for _, g := range seed {
		k := seedKey(g)
		if done[k] {
			continue
		}
		done[k] = true
		g = known(g, cat)
		g.Vis = guides.Public
		v, err := gs.Validate(g)
		if err != nil {
			log.Logf("stub", "guides: seed %s: %v", k, err)
			continue
		}
		next++
		v.ID, v.Author, v.Updated = fmt.Sprintf("g%d", next), author, now.Unix()
		if st != nil {
			if err := (storeGuides{st}).PutGuide(v, owner); err != nil {
				log.Logf("stub", "guides: seed %s: %v", k, err)
				next--
				continue
			}
		}
		out = append(out, guides.Loaded{Guide: v, Owner: owner})
		added++
	}
	if st != nil && added > 0 {
		keys := make([]string, 0, len(done))
		for k := range done {
			if k != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		if err := st.SetSetting(settingGuidesSeeded, strings.Join(keys, "\n"), now); err != nil {
			log.Logf("stub", "guides: seed: setting %s: %v", settingGuidesSeeded, err)
		}
	}
	if added > 0 {
		log.Logf("stub", "guides: seed: %d public guides by %s added", added, author)
	}
	return out
}

func seedKey(g guides.Guide) string {
	return g.Shaper + "/" + g.Role + "/" + g.Title
}

// known keeps the items and spells the catalog has (a seed made from another item list may name a few it lacks) and
// the sections left with an item.
func known(g guides.Guide, cat *guides.ListCatalog) guides.Guide {
	var secs []guides.Section
	for _, s := range g.Sections {
		var items []guides.Item
		for _, it := range s.Items {
			if cat.Item(it.ID) {
				items = append(items, it)
			}
		}
		if len(items) > 0 {
			s.Items = items
			secs = append(secs, s)
		}
	}
	g.Sections = secs
	var spells []string
	for _, sp := range g.Spells {
		if cat.Spell(sp) {
			spells = append(spells, sp)
		}
	}
	g.Spells = spells
	return g
}

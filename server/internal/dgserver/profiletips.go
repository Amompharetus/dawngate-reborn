package dgserver

// profiletips.json: what the Profile page's hovers say of an item, a battle spell or a role. The page asks for it once,
// at the first hover, so no list or match carries the texts. The numbers are the content's: the costs and texts the
// server's own game copy has (a balance change shows as soon as the content is built from it).

import (
	"encoding/json"
	"strings"

	"dawngate/server/internal/content"
)

// tipRun is a run of text: its characters and their colour, left out when plain.
type tipRun []string

type tipText struct {
	Kind     string   `json:"kind,omitempty"` // "unique", "stackable" or ""
	Title    string   `json:"title,omitempty"`
	Cooldown float64  `json:"cooldown,omitempty"` // seconds
	Text     []tipRun `json:"text"`
}

type itemTip struct {
	Name     string     `json:"name"`
	Kind     string     `json:"kind"` // basic, advanced, legendary, consumable or spell
	Cost     int        `json:"cost,omitempty"`
	Stats    [][]tipRun `json:"stats,omitempty"`
	Passives []tipText  `json:"passives,omitempty"`
	Active   *tipText   `json:"active,omitempty"`
}

type roleTip struct {
	Name  string     `json:"name"`
	Short string     `json:"short,omitempty"`
	Gives [][]tipRun `json:"gives,omitempty"`
}

type profileTipsData struct {
	Version int                `json:"version"`
	Items   map[string]itemTip `json:"items"` // by icon name, which every item in the page's data carries
	Roles   []roleTip          `json:"roles"` // in the roles' order: a seat's role less 1
}

// profileTips is profiletips.json for the content (nil: no texts).
func profileTips(c *content.Content) []byte {
	d := profileTipsData{Version: historyVersion, Items: map[string]itemTip{}, Roles: []roleTip{}}
	if c != nil {
		for _, it := range c.MatchItems {
			if it.Cheat || !iconName.MatchString(it.Name) {
				continue
			}
			t := itemTip{Name: strings.TrimSpace(it.Title), Kind: strings.ToLower(it.Tier), Cost: it.Cost}
			switch it.Category {
			case "Ability":
				t.Kind, t.Cost = "spell", 0
			case "Consumable":
				t.Kind = "consumable"
			}
			for _, s := range it.Stats {
				if len(s.Parts) > 0 {
					t.Stats = append(t.Stats, tipRuns(s.Parts, ""))
				}
			}
			for _, p := range it.Passives {
				if r := tipRuns(p.Parts, p.Text); len(r) > 0 {
					t.Passives = append(t.Passives, tipText{Kind: p.Kind, Title: p.Title, Text: r})
				}
			}
			if a := it.ActiveInfo; a != nil {
				if r := tipRuns(a.Parts, a.Text); len(r) > 0 {
					t.Active = &tipText{Kind: a.Kind, Title: a.Title, Cooldown: a.Cooldown, Text: r}
				}
			}
			d.Items[it.Name] = t
		}
		for _, r := range c.Roles {
			t := roleTip{Name: r.Name, Short: r.Short}
			for _, g := range r.Gives {
				t.Gives = append(t.Gives, tipRuns(g, ""))
			}
			d.Roles = append(d.Roles, t)
		}
	}
	b, _ := json.Marshal(d) // only plain types: can't fail
	return b
}

// tipRuns are a text's runs, or its plain text as one.
func tipRuns(parts []content.TextPart, text string) []tipRun {
	if len(parts) == 0 && text != "" {
		return []tipRun{{text}}
	}
	var out []tipRun
	for _, p := range parts {
		if p.Color == "" {
			out = append(out, tipRun{p.Text})
		} else {
			out = append(out, tipRun{p.Text, p.Color})
		}
	}
	return out
}

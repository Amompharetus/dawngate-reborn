package dgserver

import (
	"encoding/json"
	"testing"

	"dawngate/server/internal/content"
	"dawngate/server/internal/web"
)

// The hovers' texts: every item but the cheats by its icon's name, a spell without a price, the roles in their order.
func TestProfileTips(t *testing.T) {
	c := &content.Content{MatchItems: []content.MatchItem{
		{Name: "Basic_Life", Title: "Life", Tier: "Basic", Category: "Stat", Cost: 380,
			Stats:    []content.ItemStat{{Parts: []content.TextPart{{Text: "+100", Color: "#FF2929"}, {Text: " Health"}}}},
			Passives: []content.ItemPassive{{Title: "Consume I", Kind: "stackable", Text: "Heals."}}},
		{Name: "Spell_Blink", Title: "Blink", Tier: "Basic", Category: "Ability", Cost: 1,
			ActiveInfo: &content.ItemActive{Text: "Teleports.", Cooldown: 300}},
		{Name: "Cheat_God", Title: "God", Tier: "Basic", Category: "Stat", Cheat: true},
		{Name: "../x", Title: "Path", Tier: "Basic", Category: "Stat"},
	}, Roles: []content.Role{{Name: "Gladiator", Short: "Minions.", Gives: [][]content.TextPart{{{Text: "More vim."}}}}}}
	want := `{"version":1,"items":{` +
		`"Basic_Life":{"name":"Life","kind":"basic","cost":380,"stats":[[["+100","#FF2929"],[" Health"]]],` +
		`"passives":[{"kind":"stackable","title":"Consume I","text":[["Heals."]]}]},` +
		`"Spell_Blink":{"name":"Blink","kind":"spell","active":{"cooldown":300,"text":[["Teleports."]]}}},` +
		`"roles":[{"name":"Gladiator","short":"Minions.","gives":[[["More vim."]]]}]}`
	if got := string(profileTips(c)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	var d profileTipsData
	if err := json.Unmarshal(profileTips(nil), &d); err != nil || d.Version != 1 || d.Items == nil || d.Roles == nil {
		t.Errorf("without content: %+v, %v", d, err)
	}
	h, _ := newTestHistory(t, false) // the texts are nobody's: names off changes nothing
	if code, _ := h.Serve(web.HistoryProfileTips, nil); code != 200 {
		t.Errorf("code %d", code)
	}
}

package gamecontent

// The roles' texts for the Profile page's hovers (content.Role).

import (
	"regexp"
	"strings"

	"dawngate/server/internal/content"
	"dawngate/server/internal/setup/assetdata"
)

// roleTexts is where the Locale keeps each role's name; its line and its benefits are the next two entries
// (RolesTuning.role[].localizedName, localizedShortDesc and localizedLongDesc).
var roleTexts = [content.RoleCount]struct {
	script string
	name   uint32
}{{"modifier_Role_Gladiator", 0x0EF0068F}, {"modifier_Role_Tactician", 0x0EF00692},
	{"modifier_Role_Hunter", 0x0EF00695}, {"modifier_Role_Predator", 0x0EF00698}}

// roleImg starts a benefit in the long text.
var roleImg = regexp.MustCompile(`<img [^>]*>`)

// roleProximity is the one token of the long texts without a script: RolesTuning's own number, 2.0 for the Tactician.
const (
	roleProximity      = "~proximityToMinionOrCreatureDeathGoldModifier~"
	roleProximityValue = "200"
)

// roles are the four roles' texts; nil when the copy lacks one of them.
func roles(sc *scripts, loc *assetdata.Locale) []content.Role {
	var out []content.Role
	for _, r := range roleTexts {
		name, _ := loc.TextAny(r.name)
		short, _ := loc.TextAny(r.name + 1)
		long, _ := loc.TextAny(r.name + 2)
		s := sc.get(r.script)
		if strings.TrimSpace(name) == "" || s == nil {
			return nil
		}
		role := content.Role{Name: strings.TrimSpace(name), Short: strings.TrimSpace(stripTags(short))}
		long = strings.ReplaceAll(long, roleProximity, roleProximityValue)
		for i, line := range roleImg.Split(long, -1) {
			if i == 0 { // "As a Gladiator you will gain the following benefit:"
				continue
			}
			if text, parts := describe(sc, s, line, 1); text != "" {
				role.Gives = append(role.Gives, trimParts(parts))
			}
		}
		out = append(out, role)
	}
	return out
}

// trimParts takes the blanks off both ends of a text's runs.
func trimParts(p []content.TextPart) []content.TextPart {
	for len(p) > 1 && strings.TrimSpace(p[0].Text) == "" {
		p = p[1:]
	}
	if len(p) > 0 {
		p[0].Text = strings.TrimLeft(p[0].Text, " \n")
		p[len(p)-1].Text = strings.TrimRight(p[len(p)-1].Text, " \n")
	}
	return p
}

package content

// Role is one of the four roles (AssetData RolesTuning, in its order: 0 Gladiator, 1 Tactician, 2 Hunter, 3 Predator)
// for the Profile page's hovers: its name, its line and what it gives, as shaper select words them. The game-folder
// build fills them from the Locale and the role's script; empty from a dump.
type Role struct {
	Name  string       `json:"name"`
	Short string       `json:"short,omitempty"`
	Gives [][]TextPart `json:"gives,omitempty"` // one entry per benefit, in coloured runs
}

// RoleCount is how many roles there are (seats store 1 + the role's index, 0 none).
const RoleCount = 4

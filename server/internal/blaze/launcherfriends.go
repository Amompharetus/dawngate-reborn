package blaze

import (
	"sort"
	"strings"
	"time"
)

// FriendStatus is one friend as the launcher's friends list shows it.
type FriendStatus struct {
	Name  string `json:"name"`
	State string `json:"state"` // "online", "lobby", "playing", "offline"
	Kind  string `json:"kind"`  // lobby and playing: "PvP match", "Custom game", ...
	Secs  int    `json:"secs"`  // playing: seconds in the match (0 while it loads)
	// Shaper is who the friend plays ("Fenmore"): only once the match runs, so nobody sees a pick during shaper select.
	Shaper string `json:"shaper,omitempty"`
	Portrait
}

// Portrait is a player's portrait as setAvatar stored it (BasicData.Avatar): the id, and for a collection avatar the
// CollectionItem's name ("YearZero"). The launcher finds the picture in the player's own game files.
type Portrait struct {
	Avatar     uint32 `json:"avatar"`
	AvatarItem string `json:"avatarItem,omitempty"`
}

// PortraitOf is the portrait of the player with this persona id; ok is false for an id without an account.
func (s *Server) PortraitOf(id int64) (p Portrait, ok bool) {
	a, _, ok := s.Store.PersonaByID(id)
	if !ok {
		return p, false
	}
	p.Avatar = a.Avatar
	if it, ok := s.Content.Item(a.Avatar); ok {
		p.AvatarItem = it.Name
	}
	return p, true
}

// PersonaID is the persona id behind a name.
func (s *Server) PersonaID(name string) (int64, bool) {
	_, p, ok := s.Store.PersonaByName(name)
	return p.ID, ok
}

// FriendsOf lists the friends of the account with this user id: who is online first, then by name; own is the player's
// persona id. It reads the account once and the rest from memory; portrait gives a friend's portrait (PortraitOf, kept
// by the caller). A friend whose client shows it as offline is offline here too.
func (s *Server) FriendsOf(userID int64, portrait func(id int64) Portrait) (list []FriendStatus, own int64, ok bool) {
	acct, ok := s.Store.Account(userID)
	if !ok {
		return nil, 0, false
	}
	if len(acct.Personas) > 0 {
		own = acct.Personas[0].ID
	}
	type place struct {
		state, kind, shaper string
		at                  time.Time
	}
	in := map[int64]place{}
	for _, m := range s.HostedMatches() {
		p := place{state: "playing", kind: m.Kind, at: m.InGameAt}
		if m.Lobby {
			p.state = "lobby"
		}
		for _, hp := range m.Players {
			if !hp.Left {
				p.shaper = hp.Shaper
				in[hp.PersonaID] = p
			}
		}
	}
	out := make([]FriendStatus, 0, len(acct.Lists.Friends))
	for _, f := range acct.Lists.Friends {
		fs := FriendStatus{Name: f.Name, State: "offline", Portrait: portrait(f.ID)}
		if user := s.presenceOf(f.ID) & 0xFFFF; s.personaOnline(f.ID) && user != 0 && user != 0xFFFF {
			fs.State = "online"
			if p, ok := in[f.ID]; ok {
				fs.State, fs.Kind = p.state, p.kind
				if p.state == "playing" && !p.at.IsZero() {
					fs.Secs = max(int(s.Now().Sub(p.at)/time.Second), 0)
					fs.Shaper = s.classTitle(p.shaper)
				}
			}
		}
		out = append(out, fs)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if x, y := out[a].State != "offline", out[b].State != "offline"; x != y {
			return x
		}
		return out[a].Name < out[b].Name
	})
	return out, own, true
}

// classTitle is the name the game shows for a PlayerClass short name ("WarlockKnight"), "" when the content has none.
func (s *Server) classTitle(class string) string {
	if class == "" || s.Content == nil {
		return ""
	}
	for _, sh := range s.Content.Shapers {
		if strings.TrimPrefix(sh.Name, "PC_") == class {
			it, _ := s.Content.Item(sh.CatalogID)
			return strings.TrimSpace(it.Title)
		}
	}
	return ""
}

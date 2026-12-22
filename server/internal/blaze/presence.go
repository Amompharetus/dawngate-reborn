package blaze

import (
	"slices"
	"sync"

	"dawngate/server/internal/store"
)

// Friends' presence (B13b; docs/BLAZE.md *Friends, recent players and blocked users (B13b)*). The client knows
// other users only through UserSessions notifications: UserAdded makes a user known (with its extended data, whose
// CMAP[PresenceAttribute] is the presence the chat shows), UserUpdated sets its status (online or offline), and
// UserSessionExtendedDataUpdate replaces its extended data. The server keeps each online persona's presence (what
// its client last set with updateExtendedDataAttribute) and tells the persona's online friends:
//   - getLists and an add announce every member a client doesn't know yet (UserAdded, UserUpdated);
//   - a presence change goes to the friends as the persona's extended data (PresenceNotification);
//   - a login sends the friends UserUpdated online, the session's end the presence 0 (offline, which the chat's
//     presence listener 0x00AA9C40 sees) and then UserUpdated offline.
// That the original server pushed these the same way is our reading of the client, not seen.

// presenceState is each online persona's presence value.
type presenceState struct {
	mu          sync.Mutex
	value       map[int64]int64
	everVisible map[int64]bool // true once the session sent a visible userPresence (1=Available, 2=Away)
	invisible   map[int64]bool // true when the player explicitly set status to Invisible (userPresence 0 or -1)
}

// presenceOf returns persona id's broadcast presence: 0 when offline, otherwise the client's
// presence normalized so logged-in players default to Available (1) and players in a lobby
// (CREATING_GAME=1), post-game (IN_POSTGAME=3), or queue (IN_QUEUE=5) remain invitable as
// Available, while active match states (IN_GAME=2, SPECTATING=4) still report busy/in-game.
func (s *Server) presenceOf(id int64) int64 {
	if !s.personaOnline(id) {
		return 0
	}
	s.presence.mu.Lock()
	v := s.presence.value[id]
	s.presence.mu.Unlock()
	if v == 0 {
		return 1
	}
	user := v & 0xFFFF
	if user == 0 {
		user = 1
	}
	game := (v >> 16) & 0xFFFF
	switch game {
	case 1, 3, 5: // CREATING_GAME (lobby), IN_POSTGAME, IN_QUEUE -> keep invitable
		game = 0
	}
	return (game << 16) | user
}

func (s *Server) setPresence(id, v int64) {
	s.presence.mu.Lock()
	defer s.presence.mu.Unlock()
	if s.presence.value == nil {
		s.presence.value = map[int64]int64{}
	}
	if v == 0 {
		delete(s.presence.value, id)
		delete(s.presence.everVisible, id)
		delete(s.presence.invisible, id)
	} else {
		s.presence.value[id] = v
	}
}

// setClientPresence records a client-sent PresenceAttribute update (updateExtendedDataAttribute)
// and tracks whether the user explicitly set their status to Invisible (userPresence 0 or 0xFFFF).
func (s *Server) setClientPresence(id, v int64) {
	s.presence.mu.Lock()
	defer s.presence.mu.Unlock()
	if s.presence.value == nil {
		s.presence.value = map[int64]int64{}
	}
	if s.presence.everVisible == nil {
		s.presence.everVisible = map[int64]bool{}
	}
	if s.presence.invisible == nil {
		s.presence.invisible = map[int64]bool{}
	}
	user := v & 0xFFFF
	if user == 0xFFFF {
		s.presence.invisible[id] = true
	} else if user == 0 {
		if s.presence.everVisible[id] {
			s.presence.invisible[id] = true
		}
	} else {
		s.presence.everVisible[id] = true
		delete(s.presence.invisible, id)
	}
	if v == 0 {
		delete(s.presence.value, id)
	} else {
		s.presence.value[id] = v
	}
}

// isPresenceInvisible reports whether persona id currently has Invisible status set in-game.
func (s *Server) isPresenceInvisible(id int64) bool {
	s.presence.mu.Lock()
	defer s.presence.mu.Unlock()
	return s.presence.invisible[id]
}

// connsOf returns persona id's logged-in connections (the messaging relay's, B10c).
func (s *Server) connsOf(id int64) []*Conn {
	m := &s.msgs
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.online[id])
}

// onlineConnsExcept returns every logged-in connection except those belonging to persona excludeID.
func (s *Server) onlineConnsExcept(excludeID int64) []*Conn {
	m := &s.msgs
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Conn
	for pid, cs := range m.online {
		if pid == excludeID {
			continue
		}
		for _, c := range cs {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}

// presenceNotes returns UserUpdated and UserSessionExtendedDataUpdate for persona id in the order
// required by the client's PresenceMgr (0x00AA9C40 / 0x00AA9A90):
//   - online: UserUpdated(FLGS=3) first, then UserSessionExtendedDataUpdate(CMAP=presence)
//   - offline: UserSessionExtendedDataUpdate(CMAP=0) first, then UserUpdated(FLGS=1).
func (s *Server) presenceNotes(id int64) []userNote {
	acct, p, ok := s.Store.PersonaByID(id)
	if !ok {
		return nil
	}
	online := s.personaOnline(id)
	ext := presenceNote(acct, p, s.presenceOf(id), s.ShownValue(acct))
	upd := statusNote(id, online)
	if online {
		return []userNote{upd, ext}
	}
	return []userNote{ext, upd}
}

// hasMessage reports whether persona owner's inbox holds a message of type typ from persona from (B13b: a pending
// friend request).
func (m *messaging) hasMessage(owner, from, typ int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.inbox[owner], func(sm ServerMessage) bool {
		return sm.Source == from && sm.Payload.Type == typ
	})
}

// userNotes returns UserAdded and UserUpdated for persona id as things stand: its presence, online or not.
func (s *Server) userNotes(id int64) (added, status []byte, ok bool) {
	acct, p, ok := s.Store.PersonaByID(id)
	if !ok {
		return nil, nil, false
	}
	return UserAddedNotification(acct, p, s.presenceOf(id), s.ShownValue(acct)), UserUpdatedNotification(id, s.personaOnline(id)), true
}

// introduce queues UserAdded and UserUpdated for persona id before the reply, unless the client knows it already.
func (r *Request) introduce(id int64) {
	if !r.Conn.firstSight(id) {
		return
	}
	if added, status, ok := r.Server.userNotes(id); ok {
		r.NotifyFirst(ComponentUserSessions, NotifyUserAdded, "UserAdded", added)
		r.NotifyFirst(ComponentUserSessions, NotifyUserUpdated, "UserUpdated", status)
	}
}

// introduceOrRefresh queues UserAdded+UserUpdated if the client hasn't seen id yet,
// or UserSessionExtendedDataUpdate+UserUpdated if it already has.
func (r *Request) introduceOrRefresh(id int64) {
	if r.Conn.firstSight(id) {
		if added, status, ok := r.Server.userNotes(id); ok {
			r.NotifyFirst(ComponentUserSessions, NotifyUserAdded, "UserAdded", added)
			r.NotifyFirst(ComponentUserSessions, NotifyUserUpdated, "UserUpdated", status)
		}
		return
	}
	acct, p, ok := r.Server.Store.PersonaByID(id)
	if !ok {
		return
	}
	online := r.Server.personaOnline(id)
	ext := PresenceNotification(acct, p, r.Server.presenceOf(id), r.Server.ShownValue(acct))
	upd := UserUpdatedNotification(id, online)
	if online {
		r.NotifyFirst(ComponentUserSessions, NotifyUserUpdated, "UserUpdated", upd)
		r.NotifyFirst(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate, "UserSessionExtendedDataUpdate", ext)
	} else {
		r.NotifyFirst(ComponentUserSessions, NotifyUserSessionExtendedDataUpdate, "UserSessionExtendedDataUpdate", ext)
		r.NotifyFirst(ComponentUserSessions, NotifyUserUpdated, "UserUpdated", upd)
	}
}

// pushUserIfNew sends UserAdded and UserUpdated for persona id to c now, unless c's client knows it already. It
// reports whether it did.
func (s *Server) pushUserIfNew(c *Conn, id int64) bool {
	if !c.firstSight(id) {
		return false
	}
	added, status, ok := s.userNotes(id)
	if ok {
		c.Push(s, ComponentUserSessions, NotifyUserAdded, "UserAdded", added)
		c.Push(s, ComponentUserSessions, NotifyUserUpdated, "UserUpdated", status)
	}
	return true
}

// pushUserOrRefresh sends UserAdded+UserUpdated if c hasn't seen id yet, or refreshes
// its extended data and online status when c already knows id.
func (s *Server) pushUserOrRefresh(c *Conn, id int64) {
	if s.pushUserIfNew(c, id) {
		return
	}
	s.pushUserPresence(c, id)
}

// pushUserPresence pushes UserSessionExtendedDataUpdate (presence + wins) and UserUpdated (online/offline)
// for persona id to c in the order required by the client's PresenceListener (0x00AA9C40 / 0x00AA9A90):
//   - online: UserUpdated(FLGS=3) first, then UserSessionExtendedDataUpdate(presence) so GetUserPresence succeeds
//   - offline: UserSessionExtendedDataUpdate(0) first (while FLGS != 1 so PresenceListener tells Flash OFFLINE),
//     then UserUpdated(FLGS=1).
func (s *Server) pushUserPresence(c *Conn, id int64) {
	acct, p, ok := s.Store.PersonaByID(id)
	if !ok {
		return
	}
	online := s.personaOnline(id)
	ext := PresenceNotification(acct, p, s.presenceOf(id), s.ShownValue(acct))
	upd := UserUpdatedNotification(id, online)
	if online {
		c.Push(s, ComponentUserSessions, NotifyUserUpdated, "UserUpdated", upd)
		c.Push(s, ComponentUserSessions, NotifyUserSessionExtendedDataUpdate, "UserSessionExtendedDataUpdate", ext)
	} else {
		c.Push(s, ComponentUserSessions, NotifyUserSessionExtendedDataUpdate, "UserSessionExtendedDataUpdate", ext)
		c.Push(s, ComponentUserSessions, NotifyUserUpdated, "UserUpdated", upd)
	}
}

// userNote is one UserSessions notification about a user.
type userNote struct {
	id      uint16
	name    string
	payload []byte
}

// Other users' wins (B14; docs/BLAZE.md *System messages and other users' wins (B14)*). The party lobby's
// GetMemberWins (PVPLobbyUI 0x004F7370) reads a member's DMAP[0x00070034] through BlazePlatform_GetUserExtendedInfo
// (0x00AD4F90): the user from the client's UserManager (0x00C8AFD0) and the value from its extended data. A member the
// client knows only from the playgroup (PlaygroupMemberInfo.USER, acquired by 0x00C8CA30 -> 0x00C8C5E0) has none, so
// it showed 0. The server therefore tells a client about every other member of a playgroup it joins, before
// NotifyJoinPlaygroup, and every member about the one who joins, before NotifyMemberJoinedPlaygroup (answerJoin; the
// PvP party and the game's chat GG-<id>, which every client in a game joins):
//   - a user the connection's client wasn't told about gets UserAdded (with the extended data) and UserUpdated.
//     HandleUserAddedNotification (0x00C8CF90) acquires the user, creating it if needed (0x00C8C5E0), and copies DATA
//     unless an earlier UserAdded already did (bit 0 of the user's +0x2A; otherwise it only drops the extra reference,
//     0x00C8BFD0), so it fills a user the client made from a playgroup or a game roster too.
//   - a user it was told about gets UserSessionExtendedDataUpdate, whose handler (0x00C8C400) replaces a known user's
//     data: so the wins are current (UserAdded's reference keeps the user known for the session).
// After a game every client that was told about a player gets the player's new data (refreshKnownUser).

// userDataNotes returns what tells c's client about persona id with its current extended data (presence, wins):
// UserAdded and UserUpdated when c wasn't told about it yet (marking it told), else UserUpdated +
// UserSessionExtendedDataUpdate in PresenceMgr order so a stale offline FLGS=1 is always cleared.
func (s *Server) userDataNotes(c *Conn, id int64) []userNote {
	acct, p, ok := s.Store.PersonaByID(id)
	if !ok {
		return nil
	}
	online := s.personaOnline(id)
	presence := s.presenceOf(id)
	shown := s.ShownValue(acct)
	if c.firstSight(id) {
		return []userNote{{NotifyUserAdded, "UserAdded", UserAddedNotification(acct, p, presence, shown)},
			statusNote(id, online)}
	}
	if online {
		return []userNote{statusNote(id, true), presenceNote(acct, p, presence, shown)}
	}
	return []userNote{presenceNote(acct, p, 0, shown), statusNote(id, false)}
}

// knows reports whether c's client was told about user id (UserAdded) since its login.
func (c *Conn) knows(id int64) bool {
	c.kmu.Lock()
	defer c.kmu.Unlock()
	return c.known[id]
}

// refreshKnownUser sends persona id's current status and extended data (UserUpdated +
// UserSessionExtendedDataUpdate with its presence and wins) to every other logged-in connection
// whose client was told about it (B14: after a game changed its wins, so a party member's lobby
// card shows them and its presence is never left stale or offline).
func (s *Server) refreshKnownUser(id int64) {
	var notes []userNote
	for _, c := range s.onlineConnsExcept(id) {
		if !c.knows(id) {
			continue
		}
		if notes == nil {
			notes = s.presenceNotes(id)
			if len(notes) == 0 {
				return
			}
		}
		for _, n := range notes {
			c.Push(s, ComponentUserSessions, n.id, n.name, n.payload)
		}
	}
}

func presenceNote(acct store.Account, p store.Persona, presence, shown int64) userNote {
	return userNote{NotifyUserSessionExtendedDataUpdate, "UserSessionExtendedDataUpdate", PresenceNotification(acct, p, presence, shown)}
}

func statusNote(id int64, online bool) userNote {
	return userNote{NotifyUserUpdated, "UserUpdated", UserUpdatedNotification(id, online)}
}

// tellFriends sends every online observer of persona p (friends, chatroom co-members, and any
// other logged-in connection whose client already knows p via UserAdded) what changed about p
// (notes, built once from p's account), unless that client doesn't know p yet, which then gets
// UserAdded and UserUpdated (with the new state) instead.
func (s *Server) tellFriends(p store.Persona, notes func(acct store.Account) []userNote) {
	acct, _, ok := s.Store.PersonaByID(p.ID)
	if !ok {
		return
	}
	var conns []*Conn
	addConn := func(c *Conn) {
		if c == nil || slices.Contains(conns, c) {
			return
		}
		conns = append(conns, c)
	}
	for _, f := range acct.Lists.Friends {
		if f.ID != p.ID {
			for _, c := range s.connsOf(f.ID) {
				addConn(c)
			}
		}
	}
	for _, id := range s.rooms.peerIDs(p.ID) {
		if id != p.ID {
			for _, c := range s.connsOf(id) {
				addConn(c)
			}
		}
	}
	for _, c := range s.onlineConnsExcept(p.ID) {
		if c.knows(p.ID) {
			addConn(c)
		}
	}
	var ns []userNote
	for _, c := range conns {
		if s.pushUserIfNew(c, p.ID) {
			continue
		}
		if ns == nil {
			ns = notes(acct)
		}
		for _, n := range ns {
			c.Push(s, ComponentUserSessions, n.id, n.name, n.payload)
		}
	}
}

// clearGamePresence clears any high-word game/spectating presence bits for an online persona
// (preserving its low-word user status such as Available/Away/Busy) and broadcasts the refreshed
// online presence to all observers whenever the high word was non-zero.
func (s *Server) clearGamePresence(id int64) {
	if !s.personaOnline(id) {
		return
	}
	s.presence.mu.Lock()
	v := s.presence.value[id]
	if (v >> 16) == 0 {
		s.presence.mu.Unlock()
		return
	}
	user := v & 0xFFFF
	if user == 0 {
		user = 1
	}
	if s.presence.value == nil {
		s.presence.value = map[int64]int64{}
	}
	s.presence.value[id] = user
	s.presence.mu.Unlock()
	_, p, ok := s.Store.PersonaByID(id)
	if !ok {
		return
	}
	s.tellFriends(p, func(acct store.Account) []userNote {
		return []userNote{statusNote(p.ID, true), presenceNote(acct, p, s.presenceOf(p.ID), s.ShownValue(acct))}
	})
}

// presenceChanged keeps the presence the requester's client set (updateExtendedDataAttribute PresenceAttribute)
// and passes it on to every online observer after the reply, always pairing UserUpdated(FLGS=3) before
// UserSessionExtendedDataUpdate so recipients with stale FLGS=1 recover cleanly.
func (s *Server) presenceChanged(r *Request, v int64) {
	p := r.Conn.Session.Persona
	s.setClientPresence(p.ID, v)
	s.Log.Logf("blaze", "   presence of %d %q: %#x", p.ID, p.Name, v)
	r.After(func() {
		s.tellFriends(p, func(acct store.Account) []userNote {
			if s.personaOnline(p.ID) {
				return []userNote{statusNote(p.ID, true), presenceNote(acct, p, s.presenceOf(p.ID), s.ShownValue(acct))}
			}
			return []userNote{presenceNote(acct, p, 0, s.ShownValue(acct)), statusNote(p.ID, false)}
		})
	})
}

// friendsLogin runs at loginPersona: the connection's client knows no other user yet; after the reply
// every online observer hears it is online, and when its last session ends that it is offline (presence 0
// first, which the chat's presence listener sees as offline, then the status).
func (s *Server) friendsLogin(r *Request, p store.Persona) {
	c := r.Conn
	c.forgetUsers()
	c.kmu.Lock()
	again := c.statusOf == p.ID // loginPersona twice in one session: the hook is there already
	c.statusOf = p.ID
	c.kmu.Unlock()
	if again {
		return
	}
	s.setPresence(p.ID, 1) // clear any stale in-game presence from a dead/reconnecting session
	r.After(func() {
		s.tellFriends(p, func(acct store.Account) []userNote {
			return []userNote{statusNote(p.ID, true), presenceNote(acct, p, s.presenceOf(p.ID), s.ShownValue(acct))}
		})
	})
	c.OnSessionEnd(func() {
		c.kmu.Lock()
		c.statusOf = 0
		c.kmu.Unlock()
		if s.personaOnline(p.ID) {
			return // still logged in on another connection
		}
		s.setPresence(p.ID, 0)
		s.tellFriends(p, func(acct store.Account) []userNote {
			return []userNote{presenceNote(acct, p, 0, s.ShownValue(acct)), statusNote(p.ID, false)}
		})
	})
}

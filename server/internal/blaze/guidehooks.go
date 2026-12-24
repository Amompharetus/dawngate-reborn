// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package blaze

import (
	"strings"

	"dawngate/server/internal/store"
)

// The community item guides' account hooks (SHOPGUIDES, internal/guides via dgserver's wireGuides). Users are personas,
// as the UI channel names them.

// PersonaName is the persona's display name ("" without one).
func (s *Server) PersonaName(persona int64) string {
	if s.Store == nil {
		return ""
	}
	if _, p, ok := s.Store.PersonaByID(persona); ok {
		return p.Name
	}
	return ""
}

// AreFriends says whether persona a has persona b on its friends list (friendships are mutual, B13b).
func (s *Server) AreFriends(a, b int64) bool {
	if s.Store == nil || a == b {
		return false
	}
	acct, _, ok := s.Store.PersonaByID(a)
	if !ok {
		return false
	}
	for _, m := range acct.Lists.Friends {
		if m.ID == b {
			return true
		}
	}
	return false
}

// IsAdminPersona says whether the persona's account has the admin role.
func (s *Server) IsAdminPersona(persona int64) bool {
	if s.Store == nil {
		return false
	}
	acct, _, ok := s.Store.PersonaByID(persona)
	if !ok {
		return false
	}
	c, found, err := s.Store.CredentialsByID(acct.UserID)
	return err == nil && found && c.Role == store.RoleAdmin
}

// PersonaInSetting says whether the persona's name is one of the comma-separated names of a server setting (e.g.
// guides.writers, guides.moderators: dgserver's --guides-writers and --guides-moderators store them), case ignored.
func (s *Server) PersonaInSetting(persona int64, key string) bool {
	if s.Store == nil {
		return false
	}
	v, _, found, err := s.Store.Setting(key)
	if err != nil || !found || v == "" {
		return false
	}
	name := strings.ToLower(s.PersonaName(persona))
	if name == "" {
		return false
	}
	for _, n := range strings.Split(v, ",") {
		if strings.ToLower(strings.TrimSpace(n)) == name {
			return true
		}
	}
	return false
}

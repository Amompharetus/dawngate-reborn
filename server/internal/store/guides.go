// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package store

import (
	"database/sql"
	"errors"
)

// GuideRow is one community item guide as stored (SHOPGUIDES, migration 13): internal/guides keeps the rules, the
// store keeps the rows. Body is the guide's validated JSON.
type GuideRow struct {
	ID      string
	Owner   int64
	Shaper  string
	Role    string
	Vis     string
	Body    string
	Votes   int
	Updated int64
	Hidden  bool
}

// GuideVote is one persona's vote on a guide (1 or -1).
type GuideVote struct {
	Guide string
	Voter int64
	Dir   int
}

// GuideFav is a persona's favourite guide.
type GuideFav struct {
	Persona int64
	Guide   string
}

// GuidePin is the guide a persona's in-match shop opens on for one Shaper.
type GuidePin struct {
	Persona int64
	Shaper  string
	Guide   string
}

// GuideData is every guide row, read once when dgserver starts (guides.Service.Load).
type GuideData struct {
	Guides []GuideRow
	Votes  []GuideVote
	Favs   []GuideFav
	Pins   []GuidePin
}

// LoadGuides reads every guide, vote, favourite and pin.
func (s *Store) LoadGuides() (GuideData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var d GuideData
	err := each(s.db, func(r *sql.Rows) error {
		var g GuideRow
		if err := r.Scan(&g.ID, &g.Owner, &g.Shaper, &g.Role, &g.Vis, &g.Body, &g.Votes, &g.Updated, &g.Hidden); err != nil {
			return err
		}
		d.Guides = append(d.Guides, g)
		return nil
	}, `SELECT id, owner, shaper, role, vis, body, votes, updated, hidden FROM guides ORDER BY id`)
	if err == nil {
		err = each(s.db, func(r *sql.Rows) error {
			var v GuideVote
			if err := r.Scan(&v.Guide, &v.Voter, &v.Dir); err != nil {
				return err
			}
			d.Votes = append(d.Votes, v)
			return nil
		}, `SELECT guide, voter, dir FROM guide_votes ORDER BY guide, voter`)
	}
	if err == nil {
		err = each(s.db, func(r *sql.Rows) error {
			var f GuideFav
			if err := r.Scan(&f.Persona, &f.Guide); err != nil {
				return err
			}
			d.Favs = append(d.Favs, f)
			return nil
		}, `SELECT persona, guide FROM guide_favs ORDER BY persona, guide`)
	}
	if err == nil {
		err = each(s.db, func(r *sql.Rows) error {
			var p GuidePin
			if err := r.Scan(&p.Persona, &p.Shaper, &p.Guide); err != nil {
				return err
			}
			d.Pins = append(d.Pins, p)
			return nil
		}, `SELECT persona, shaper, guide FROM guide_pins ORDER BY persona, shaper`)
	}
	return d, err
}

// PutGuide stores a guide, new or changed (its votes and hidden flag are kept: SetGuideVote and SetGuideHidden own
// them).
func (s *Store) PutGuide(g GuideRow) error {
	if g.ID == "" {
		return errors.New("a guide without an id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO guides (id, owner, shaper, role, vis, body, votes, updated, hidden)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET owner = excluded.owner, shaper = excluded.shaper, role = excluded.role,
			vis = excluded.vis, body = excluded.body, updated = excluded.updated`,
		g.ID, g.Owner, g.Shaper, g.Role, g.Vis, g.Body, g.Votes, g.Updated, g.Hidden)
	return err
}

// DeleteGuide removes a guide with its votes, favourites and pins.
func (s *Store) DeleteGuide(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM guides WHERE id = ?`, id)
	return err
}

// SetGuideVote sets voter's vote on a guide (dir 1 or -1; 0 takes it back) and the guide's total with it, in one
// transaction. It returns the new total.
func (s *Store) SetGuideVote(guide string, voter int64, dir int) (int, error) {
	if dir < -1 || dir > 1 {
		return 0, errors.New("bad vote")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if dir == 0 {
		_, err = tx.Exec(`DELETE FROM guide_votes WHERE guide = ? AND voter = ?`, guide, voter)
	} else {
		_, err = tx.Exec(`INSERT INTO guide_votes (guide, voter, dir) VALUES (?, ?, ?)
			ON CONFLICT (guide, voter) DO UPDATE SET dir = excluded.dir`, guide, voter, dir)
	}
	if err != nil {
		return 0, err
	}
	var total int
	if err := tx.QueryRow(`SELECT COALESCE(SUM(dir), 0) FROM guide_votes WHERE guide = ?`, guide).Scan(&total); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE guides SET votes = ? WHERE id = ?`, total, guide); err != nil {
		return 0, err
	}
	return total, tx.Commit()
}

// SetGuideFav marks or unmarks a favourite.
func (s *Store) SetGuideFav(persona int64, guide string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if on {
		_, err = s.db.Exec(`INSERT OR IGNORE INTO guide_favs (persona, guide) VALUES (?, ?)`, persona, guide)
	} else {
		_, err = s.db.Exec(`DELETE FROM guide_favs WHERE persona = ? AND guide = ?`, persona, guide)
	}
	return err
}

// SetGuidePin pins a guide for one Shaper ("" unpins).
func (s *Store) SetGuidePin(persona int64, shaper, guide string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if guide == "" {
		_, err = s.db.Exec(`DELETE FROM guide_pins WHERE persona = ? AND shaper = ?`, persona, shaper)
	} else {
		_, err = s.db.Exec(`INSERT INTO guide_pins (persona, shaper, guide) VALUES (?, ?, ?)
			ON CONFLICT (persona, shaper) DO UPDATE SET guide = excluded.guide`, persona, shaper, guide)
	}
	return err
}

// SetGuideHidden hides a guide from everyone but its author, or shows it again (a moderator's call).
func (s *Store) SetGuideHidden(guide string, hidden bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE guides SET hidden = ? WHERE id = ?`, hidden, guide)
	return err
}

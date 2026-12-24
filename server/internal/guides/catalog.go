// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 the OpenDawngateServer contributors.

package guides

import (
	"errors"
	"strings"
)

// ListCatalog is a Catalog over the item list the setup writes for the Collection (UI/Scaleform/Collection/
// dgitems.json, moviepatch's ItemList): its items and spells, and Order (the items without the spells, the list build
// codes index). NameOf and FriendsOf come from the account store (blaze); nil means no names and no friends.
type ListCatalog struct {
	items, spells map[string]bool
	Order         []string
	NameOf        func(user int64) string
	FriendsOf     func(a, b int64) bool
}

// LightningOnly are the items of the Lightning custom game mode only (Amom, 2026-12-20): never in a standard guide,
// a build code or the shop's lists, even if a later item list names them.
var LightningOnly = map[string]bool{"Legendary_Progress": true, "Legendary_Action": true, "Legendary_Motivation": true,
	"Advanced_Action": true}

// ParseItemList reads "dawngate-collitems\t2" text: "item\t<name>\t<title>\t<kind>\t..." lines, kind spell for spells.
func ParseItemList(text string) (*ListCatalog, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	if len(lines) < 2 || lines[0] != "dawngate-collitems\t2" {
		return nil, errors.New("not a dawngate-collitems 2 list")
	}
	c := &ListCatalog{items: map[string]bool{}, spells: map[string]bool{}}
	for _, l := range lines[1:] {
		f := strings.Split(l, "\t")
		if f[0] != "item" || len(f) != 7 {
			continue
		}
		if f[3] == "spell" {
			c.spells[f[1]] = true
			c.spells[f[2]] = true // the spellbook names spells by title (Blink, Vanquish)
			continue
		}
		if LightningOnly[f[1]] {
			continue
		}
		c.items[f[1]] = true
		c.Order = append(c.Order, f[1])
	}
	if len(c.Order) == 0 {
		return nil, errors.New("no items in the list")
	}
	return c, nil
}

func (c *ListCatalog) Item(id string) bool    { return c.items[id] }
func (c *ListCatalog) Spell(name string) bool { return c.spells[name] }
func (c *ListCatalog) Name(user int64) string {
	if c.NameOf == nil {
		return ""
	}
	return c.NameOf(user)
}
func (c *ListCatalog) Friends(a, b int64) bool { return c.FriendsOf != nil && c.FriendsOf(a, b) }

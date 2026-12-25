package content

import "slices"

// releasedShaper is a shaper Dawngate Reborn added whose text and skins aren't in build 854's own data.
type releasedShaper struct {
	Class, Title string // its PlayerClass and its name in the client
	Skins        []Item // its skins build 854 has no CollectionItem for
}

// releasedShapers are the shapers players can pick although a content file made from the game's data has no title for
// them. The client has Rezen's text in Locale\en-us\AA_Weaver.package and his models and skin in zz_Weaver.snap, but the
// content file is made from AssetData.snap and Locale.package alone (gamecontent.Build), so each new one leaves Rezen
// without a title, and Listed then keeps him out of shaper select, the pools and the draft.
var releasedShapers = []releasedShaper{
	{Class: "PC_Weaver", Title: "Rezen", Skins: []Item{
		{CatalogID: 309000001, Name: "Weaver_SpiderLord", Type: "shaper skin", ItemType: ItemShaperSkin, Status: StatusNone,
			Asset: "Weaver_SpiderLord.Noun", Title: "Spider Lord Rezen", MaxOwnable: 1, Shaper: "PC_Weaver"},
	}},
}

// applyReleased gives the released shapers their titles and their missing skins when a content file is loaded, so it
// doesn't matter how the file was made. What the file says itself stays. Content without any title stays as it is: there
// every shaper counts as listed (Listed), and one title would hide the others.
func (c *Content) applyReleased() {
	if !slices.ContainsFunc(c.Items, func(it Item) bool { return it.Title != "" }) {
		return
	}
	for _, r := range releasedShapers {
		found := false
		for i := range c.Items {
			if it := &c.Items[i]; it.ItemType == ItemShaper && it.Shaper == r.Class {
				found = true
				if it.Title == "" {
					it.Title = r.Title
				}
			}
		}
		if !found {
			continue
		}
		for i := range c.Shapers {
			if s := &c.Shapers[i]; s.Name == r.Class && s.Title == "" {
				s.Title = r.Title
			}
		}
		for _, skin := range r.Skins {
			if !slices.ContainsFunc(c.Items, func(it Item) bool {
				return it.CatalogID == skin.CatalogID || it.Asset == skin.Asset
			}) {
				c.Items = append(c.Items, skin)
			}
		}
	}
	slices.SortStableFunc(c.Items, func(a, b Item) int {
		switch {
		case a.CatalogID < b.CatalogID:
			return -1
		case a.CatalogID > b.CatalogID:
			return 1
		}
		return 0
	})
}

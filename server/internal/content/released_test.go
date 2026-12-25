package content

import (
	"path/filepath"
	"testing"
)

func releasedFile(t *testing.T, items []Item, shapers []Shaper) *Content {
	t.Helper()
	path := filepath.Join(t.TempDir(), "content.json")
	if err := (&Content{Format: Format, Items: items, Shapers: shapers}).Write(path); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A content file made from the game's own data has Rezen without a title and without his skin: loading it adds both.
// WeaponMaster, untitled too, stays unlisted, and what a file says itself stays.
func TestReleasedShapers(t *testing.T) {
	alpha := Item{CatalogID: 1, Name: "alpha", ItemType: ItemShaper, Asset: "alpha.Noun", Title: "Fenmore", Shaper: "PC_Alpha"}
	weapon := Item{CatalogID: 304692458, Name: "WeaponMaster", ItemType: ItemShaper, Asset: "WeaponMaster.Noun", Shaper: "PC_WeaponMaster"}
	weaver := Item{CatalogID: 305372871, Name: "Weaver", ItemType: ItemShaper, Asset: "Weaver.Noun", Shaper: "PC_Weaver"}
	classes := []Shaper{{Name: "PC_Alpha", Title: "Fenmore"}, {Name: "PC_Weaver"}}

	c := releasedFile(t, []Item{alpha, weapon, weaver}, classes)
	listed := c.Listed()
	if it, ok := c.Item(weaver.CatalogID); !ok || it.Title != "Rezen" || !listed(it) {
		t.Errorf("Rezen: %+v", it)
	}
	if it, _ := c.Item(weapon.CatalogID); listed(it) {
		t.Errorf("WeaponMaster is listed: %+v", it)
	}
	if it, ok := c.Item(309000001); !ok || it.Shaper != "PC_Weaver" || it.ItemType != ItemShaperSkin {
		t.Errorf("Rezen's skin: %+v", it)
	}
	if c.Shapers[1].Title != "Rezen" {
		t.Errorf("Rezen's class: %+v", c.Shapers[1])
	}

	own := weaver
	own.Title = "Rezen the Weaver"
	skin := Item{CatalogID: 77, Name: "Weaver_SpiderLord", ItemType: ItemShaperSkin, Asset: "Weaver_SpiderLord.Noun", Shaper: "PC_Weaver"}
	c = releasedFile(t, []Item{alpha, own, skin}, classes)
	if it, _ := c.Item(weaver.CatalogID); it.Title != own.Title || len(c.Items) != 3 {
		t.Errorf("a file with Rezen in it changed: %+v", c.Items)
	}

	// no title anywhere: every shaper counts as listed, and must go on doing so
	bare := alpha
	bare.Title = ""
	c = releasedFile(t, []Item{bare, weaver}, nil)
	if it, _ := c.Item(bare.CatalogID); !c.Listed()(it) || len(c.Items) != 2 {
		t.Errorf("content without titles changed: %+v", c.Items)
	}
	// no Rezen in the file: nothing to add
	if c = releasedFile(t, []Item{alpha}, nil); len(c.Items) != 1 {
		t.Errorf("content without Rezen changed: %+v", c.Items)
	}
}

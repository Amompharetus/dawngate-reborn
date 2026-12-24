package content

import "path/filepath"

// The Profile page's art (common/profile.html): PNGs the setup cuts from the operator's own game copy beside the
// content file, as the item icons (art.go). Never committed or shipped.

// The portraits' sizes in the Profile's art (the texture halved): the small one everywhere, the large one
// where a Shaper has no picture of its own (the deploy kit's tall_ and wide_ files), so a list loads and holds few pixels.
const (
	ProfilePortraitSize      = 64
	ProfilePortraitLargeSize = 256
)

// ProfileCut is one picture: a texture of the game, or the X, Y, W, H cut out of it (W 0: all of it), halved until
// no side is over Max (0: as it is).
type ProfileCut struct {
	File       string
	Src        string
	X, Y, W, H int
	Max        int
}

const (
	aarAtlas = "UI/Scaleform/Battlegrounds/AfterActionReviewUI_I1D.dds" // the After Action Review's
	ctlAtlas = "UI/Scaleform/CDN/swf/art/Controls_Source_I4.dds"        // the front end's tabs and buttons
	icoAtlas = "UI/Scaleform/CDN/swf/art/Icons_Source_I1.dds"           // the native Profile's large icons
	roleArt  = "UI/Icons/RolesIcons/textures/"
)

// ProfileCuts are the page's pictures beside the portraits: the four role icons (the RolesTuning's own), the After
// Action Review's stat icons, the front end's tab and button plates and the native Profile's large icons. The mockup is
// drawn with the same cuts.
var ProfileCuts = []ProfileCut{
	{File: "role_1.png", Src: roleArt + "Role_Carry.dds", Max: 64},
	{File: "role_2.png", Src: roleArt + "Role_Support.dds", Max: 64},
	{File: "role_3.png", Src: roleArt + "Role_Jungler.dds", Max: 64},
	{File: "role_4.png", Src: roleArt + "Role_Roamer.dds", Max: 64},
	{File: "i_assists.png", Src: aarAtlas, X: 0, Y: 464, W: 24, H: 24},
	{File: "i_deaths.png", Src: aarAtlas, X: 0, Y: 387, W: 24, H: 24},
	{File: "i_cs.png", Src: aarAtlas, X: 0, Y: 438, W: 24, H: 24},
	{File: "i_level.png", Src: aarAtlas, X: 0, Y: 594, W: 24, H: 24},
	{File: "i_vim.png", Src: aarAtlas, X: 0, Y: 490, W: 24, H: 24},
	{File: "i_kills.png", Src: aarAtlas, X: 0, Y: 543, W: 24, H: 24},
	{File: "i_damage.png", Src: aarAtlas, X: 0, Y: 569, W: 24, H: 24},
	{File: "tab.png", Src: ctlAtlas, X: 331, Y: 121, W: 149, H: 34},
	{File: "tab_on.png", Src: ctlAtlas, X: 480, Y: 121, W: 148, H: 34},
	{File: "btn.png", Src: ctlAtlas, X: 922, Y: 121, W: 99, H: 32}, // the header's GO!
	{File: "btn_hot.png", Src: ctlAtlas, X: 588, Y: 165, W: 149, H: 30},
	{File: "big_wins.png", Src: icoAtlas, X: 160, Y: 0, W: 78, H: 78},
	{File: "big_kills.png", Src: icoAtlas, X: 80, Y: 0, W: 78, H: 78},
	{File: "big_assists.png", Src: icoAtlas, X: 0, Y: 0, W: 78, H: 78},
}

// ProfileArtDir is the folder of the Profile's pictures beside a content file.
func ProfileArtDir(contentFile string) string {
	return filepath.Join(filepath.Dir(contentFile), "profileart")
}

// ProfilePortraitFile is a shaper's portrait in ProfileArtDir ("shaper_PC_Alpha.png").
func ProfilePortraitFile(shaper string) string { return "shaper_" + shaper + ".png" }

// ProfilePortraitLargeFile is the large one ("shaper_PC_Alpha_l.png").
func ProfilePortraitLargeFile(shaper string) string { return "shaper_" + shaper + "_l.png" }

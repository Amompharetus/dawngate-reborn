package moviepatch

import (
	_ "embed"
)

// OptionsTags are the Options menu's gameplay tab's four tags (client_ui/options, DragGrabOption:
// OptionDragGrab, OptionAttackMoveCursor, OptionFrameRateLimit dropdown + proxy bits, and _hudB0..2
// proxy bits for OptionHudScale).
var OptionsTags = mustHex(optionsTagsHex)

//go:embed options_tags.hex
var optionsTagsHex string

// OptionsGraphicsTags are the Options menu's Graphics tab's four tags (HudScaleOption + native card symbols
// 84 -> HudCardBody, 87 -> HudCardHeader): adds the HUD Scale card below Mode.
var OptionsGraphicsTags = mustHex(optionsGraphicsTagsHex)

//go:embed optionsgraphics_tags.hex
var optionsGraphicsTagsHex string

// OptionsGraphics is the Options menu's HUD Scale card in the Graphics tab: UI/Scaleform/Options/Options_Graphics.gfx
// from game\Data\Options.snap, packed alongside Options_GameSettings.gfx into game\Data\zz_Options.snap.
// The tab's character ids end at 88 and its root depths at 104, so 2000 is free.
var OptionsGraphics = Spec{What: "the Options menu's HUD Scale dropdown", Source: "game/Data/Options.snap",
	Rel: "game/Data/zz_Options.snap", MoviePath: "UI/Scaleform/Options/Options_Graphics.gfx",
	Class: "HudScaleOption", CharID: 2000, Depth: 2000, Tags: OptionsGraphicsTags}

// Options is the Options menu's custom controls: Options_GameSettings.gfx (drag scroll, attack move cursor,
// frame rate limit) and Options_Graphics.gfx (HUD Scale) from game\Data\Options.snap into game\Data\zz_Options.snap.
var Options = Spec{What: "the Options menu's drag scroll check box", Source: "game/Data/Options.snap",
	Rel: "game/Data/zz_Options.snap", MoviePath: "UI/Scaleform/Options/Options_GameSettings.gfx",
	Class: "DragGrabOption", CharID: 2000, Depth: 2000, Tags: OptionsTags,
	ExtraMovies: []Spec{OptionsGraphics}}

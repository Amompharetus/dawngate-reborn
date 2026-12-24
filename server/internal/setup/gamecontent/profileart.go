package gamecontent

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"

	"dawngate/server/internal/content"
	"dawngate/server/internal/setup/dds"
	"dawngate/server/internal/setup/depot"
)

// ProfileArt says what WriteProfileArt found and wrote. Missing are the pictures whose texture the copy lacks: the
// page shows letters or plain panels in their place, so they are no error.
type ProfileArt struct {
	Files, Written int
	Missing        []string
}

func (a ProfileArt) Summary() string {
	s := fmt.Sprintf("%d profile pictures", a.Files)
	if len(a.Missing) > 0 {
		s += fmt.Sprintf(", %d without a texture (%s, ...)", len(a.Missing), a.Missing[0])
	}
	return s
}

// WriteProfileArt writes the Profile page's pictures (content.ProfileCuts and a portrait per shaper) into
// content.ProfileArtDir from the operator's game copy: those missing or not of their size. With check, nothing is
// written and Written counts what would be.
func WriteProfileArt(gameDir, contentFile string, c *content.Content, check bool) (ProfileArt, error) {
	var a ProfileArt
	data, err := DataDir(gameDir)
	if err != nil {
		return a, err
	}
	d, err := depot.OpenData(data)
	if err != nil {
		return a, fmt.Errorf("gamecontent: %w", err)
	}
	defer d.Close()
	cuts := append([]content.ProfileCut{}, content.ProfileCuts...)
	for _, s := range c.Shapers {
		if s.Portrait != "" {
			cuts = append(cuts, content.ProfileCut{File: content.ProfilePortraitFile(s.Name), Src: s.Portrait,
				Max: content.ProfilePortraitSize}, content.ProfileCut{File: content.ProfilePortraitLargeFile(s.Name),
				Src: s.Portrait, Max: content.ProfilePortraitLargeSize})
		}
	}
	dir := content.ProfileArtDir(contentFile)
	sheets := map[string]*sheet{}
	for _, cut := range cuts {
		if !d.Has(cut.Src) {
			a.Missing = append(a.Missing, cut.File)
			continue
		}
		a.Files++
		dst := filepath.Join(dir, cut.File)
		if cutCurrent(dst, cut) {
			continue
		}
		a.Written++
		if check {
			continue
		}
		sh := sheets[cut.Src]
		if sh == nil {
			raw, err := d.Read(cut.Src)
			if err != nil {
				return a, fmt.Errorf("gamecontent: %s: %w", cut.Src, err)
			}
			sh = &sheet{}
			if sh.w, sh.h, sh.px, err = dds.Decode(raw); err != nil {
				return a, fmt.Errorf("gamecontent: %s: %w", cut.Src, err)
			}
			if cut.W > 0 { // an atlas is read once for its cuts
				sheets[cut.Src] = sh
			}
		}
		w, h, px, err := sh.cut(cut)
		if err != nil {
			return a, fmt.Errorf("gamecontent: %s: %w", cut.File, err)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return a, err
		}
		if err := writePNG(dst, w, h, px); err != nil {
			return a, err
		}
	}
	return a, nil
}

// sheet is a decoded texture (RGBA).
type sheet struct {
	w, h int
	px   []byte
}

func (s *sheet) cut(c content.ProfileCut) (w, h int, px []byte, err error) {
	w, h, px = s.w, s.h, s.px
	if c.W > 0 {
		if c.X < 0 || c.Y < 0 || c.H <= 0 || c.X+c.W > s.w || c.Y+c.H > s.h {
			return 0, 0, nil, fmt.Errorf("%d,%d %dx%d is outside the %dx%d texture %s", c.X, c.Y, c.W, c.H, s.w, s.h, c.Src)
		}
		w, h, px = c.W, c.H, make([]byte, 0, 4*c.W*c.H)
		for y := c.Y; y < c.Y+c.H; y++ {
			px = append(px, s.px[4*(y*s.w+c.X):4*(y*s.w+c.X+c.W)]...)
		}
	}
	for c.Max > 0 && (w > c.Max || h > c.Max) {
		w, h, px = dds.Downsample(w, h, px)
	}
	return w, h, px, nil
}

// cutCurrent: a readable PNG of the cut's size (of at most Max without one).
func cutCurrent(file string, c content.ProfileCut) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		return false
	}
	if c.W > 0 && c.Max == 0 {
		return cfg.Width == c.W && cfg.Height == c.H
	}
	return cfg.Width > 0 && (c.Max == 0 || cfg.Width <= c.Max && cfg.Height <= c.Max)
}

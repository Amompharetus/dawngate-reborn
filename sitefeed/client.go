package main

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"regexp"
)

// The client's home page reads its own copy of the patch notes and events, from the folder CLIENT_DIR (news/ beside
// home.html). Its web view is from 2011: it knows no WebP, and big pictures cost it memory, so every picture is saved
// again as a JPEG at most clientWide pixels wide. A picture Go can't read is left out; the page then shows Shaper art.

const (
	clientWide   = 1600
	coverWide    = 1200       // a narrower event cover would look blurred across the whole screen
	clientPixels = 40_000_000 // a bigger picture isn't decoded
)

func (f *feed) clientFeed() *feed {
	c := *f
	c.Out = f.Client
	return &c
}

var coverHash = regexp.MustCompile(`^(?:a_)?[0-9a-f]{32}$`)

// withCovers gives the next event its own cover from Discord, if that is big enough; the page shows Lillin otherwise.
func (f *feed) withCovers(ctx context.Context, events []event, covers map[string]string) []event {
	out, keep := append([]event{}, events...), map[string]bool{}
	c := *f
	c.Out = filepath.Join(f.Client, "covers")
	if len(out) > 0 && coverHash.MatchString(covers[out[0].ID]) {
		e, hash := &out[0], covers[out[0].ID]
		name := hash + ".jpg"
		if raw := c.picture(ctx, attachment{ID: hash, URL: f.CDN + "/guild-events/" + e.ID + "/" + hash + ".png?size=2048", Type: "image/png"}); raw != "" {
			keep[raw] = true
			if wide(filepath.Join(c.Out, "img", raw)) < coverWide {
				f.note("event cover", "left out: narrower than 1200 pixels")
			} else if b, err := clientPicture(filepath.Join(c.Out, "img", raw)); err != nil {
				f.note("event cover", "left out: "+err.Error())
			} else if c.writeBytes("img/"+name, b) == nil {
				e.Image, keep[name] = name, true
			}
		}
	}
	c.prune(keep)
	return out
}

func wide(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	cfg, _, _ := image.DecodeConfig(bytes.NewReader(b))
	return cfg.Width
}

// clientPatches writes the client's patches.json and its pictures. pics holds each item's file name in Out/img ("" = none).
func (f *feed) clientPatches(items []item, pics []string) error {
	if f.Client == "" {
		return nil
	}
	c, keep, out := f.clientFeed(), map[string]bool{}, append([]item{}, items...)
	for i := range out {
		out[i].Image = ""
		if pics[i] == "" {
			continue
		}
		name := pics[i][:len(pics[i])-len(filepath.Ext(pics[i]))] + ".jpg"
		if _, err := os.Stat(filepath.Join(c.Out, "img", name)); err != nil {
			b, err := clientPicture(filepath.Join(f.Out, "img", pics[i]))
			if err != nil {
				f.note("client picture "+pics[i], "left out: "+err.Error())
				continue
			}
			if err := c.writeBytes("img/"+name, b); err != nil {
				return err
			}
		}
		out[i].Image, keep[name] = name, true
	}
	if err := c.write("patches.json", map[string]any{"updated": now(), "items": out}); err != nil {
		return err
	}
	c.prune(keep)
	return nil
}

func clientPicture(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width*cfg.Height > clientPixels {
		return nil, image.ErrFormat
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, shrink(src), &jpeg.Options{Quality: 84}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shrink averages src down to at most clientWide pixels wide, over the page's dark background where it is transparent.
func shrink(src image.Image) image.Image {
	sb := src.Bounds()
	w, h := sb.Dx(), sb.Dy()
	if w > clientWide {
		w, h = clientWide, max(1, h*clientWide/w)
	}
	back := [3]uint32{19 * 257, 17 * 257, 16 * 257}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*sb.Dy()/h, (y+1)*sb.Dy()/h
		for x := range w {
			x0, x1 := x*sb.Dx()/w, (x+1)*sb.Dx()/w
			var sum [4]uint64
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					r, g, b, a := src.At(sb.Min.X+xx, sb.Min.Y+yy).RGBA()
					for i, v := range [4]uint32{r, g, b, a} {
						sum[i] += uint64(v)
					}
				}
			}
			n, o := uint64((y1-y0)*(x1-x0)), dst.PixOffset(x, y)
			open := 0xffff - sum[3]/n
			for i := range 3 {
				dst.Pix[o+i] = uint8((sum[i]/n + uint64(back[i])*open/0xffff) >> 8)
			}
			dst.Pix[o+3] = 255
		}
	}
	return dst
}

// prune removes the pictures no item uses any more.
func (f *feed) prune(keep map[string]bool) {
	old, _ := os.ReadDir(filepath.Join(f.Out, "img"))
	for _, e := range old {
		if !keep[e.Name()] {
			if err := os.Remove(filepath.Join(f.Out, "img", e.Name())); err != nil {
				log.Printf("old picture: %v", err)
			}
		}
	}
}

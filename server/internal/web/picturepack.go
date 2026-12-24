package web

// The small pictures of the game's pages in one answer (".../common/pictures.pack"): the item icons and the Profile's
// portraits, role icons and plates. A look through the Profile shows some 150 of them, and through the tunnel every
// request is a TLS connection of its own, of which the gateway lets in 30 and then one a second per address. The
// launcher's front asks for the pack once and answers the pages from it; a picture that isn't in it (the Shapers' large
// art) is still asked for by itself.
//
// Format: PackMagic, then for each picture the line "<folder>/<file> <bytes>\n" and the file.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"dawngate/server/internal/logging"
)

const (
	// PicturePackSuffix is the pack's place in the web content's common folder.
	PicturePackSuffix = "/common/pictures.pack"
	// PackMagic opens a pack.
	PackMagic = "DGPICS1\n"
	// PackPictureMax is the largest file in a pack (the icons and small portraits are 64 x 64, up to about 15 KB).
	PackPictureMax = 20 << 10
	// PackMax is the largest pack.
	PackMax = 8 << 20
)

// picturePack is the server's pack, made at the first request: the pictures change only with a new setup.
type picturePack struct {
	once sync.Once
	body []byte
	etag string
}

// makePack packs the small files of the folders, in the order of their names.
func makePack(folders map[string]*ItemIcons) []byte {
	out := bytes.NewBufferString(PackMagic)
	parts := make([]string, 0, len(folders))
	for part := range folders {
		parts = append(parts, part)
	}
	sort.Strings(parts)
	for _, part := range parts {
		ic := folders[part]
		if ic == nil {
			continue
		}
		names := make([]string, 0, len(ic.Names))
		for name := range ic.Names {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			file := filepath.Join(ic.Dir, name)
			st, err := os.Stat(file)
			if err != nil || st.Size() == 0 || st.Size() > PackPictureMax || strings.ContainsAny(name, " \n") {
				continue
			}
			b, err := os.ReadFile(file)
			if err != nil || len(b) > PackPictureMax || out.Len()+len(b)+200 > PackMax {
				continue
			}
			fmt.Fprintf(out, "%s/%s %d\n", filepath.Base(part), name, len(b))
			out.Write(b)
		}
	}
	return out.Bytes()
}

// ReadPack returns a pack's pictures by "<folder>/<file>".
func ReadPack(b []byte) (map[string][]byte, error) {
	bad := errors.New("not a picture pack")
	if !bytes.HasPrefix(b, []byte(PackMagic)) {
		return nil, bad
	}
	b = b[len(PackMagic):]
	out := map[string][]byte{}
	for len(b) > 0 {
		line, _, ok := bytes.Cut(b[:min(len(b), 200)], []byte("\n"))
		name, size, ok2 := strings.Cut(string(line), " ")
		n, err := strconv.Atoi(size)
		if b = b[min(len(b), len(line)+1):]; !ok || !ok2 || err != nil || n <= 0 || n > PackPictureMax || n > len(b) {
			return nil, bad
		}
		out[name], b = b[:n:n], b[n:]
	}
	return out, nil
}

// PackName is a picture path's name in a pack ("": not a picture).
func PackName(p string) string {
	for _, part := range []string{ItemIconsPart, ProfileArtPart} {
		if name := pictureName(p, part); strings.HasSuffix(name, ".png") {
			return filepath.Base(part) + "/" + name
		}
	}
	return ""
}

func (h *HTTP) servePack(c net.Conn, peer, method, ifNoneMatch string) {
	const who = "http"
	p := &h.pack
	p.once.Do(func() {
		p.body = makePack(map[string]*ItemIcons{ItemIconsPart: h.ItemIcons, ProfileArtPart: h.ProfileArt})
		sum := sha256.Sum256(p.body)
		p.etag = `"` + hex.EncodeToString(sum[:8]) + `"`
	})
	status, body := "200 OK", p.body
	if ifNoneMatch == p.etag {
		status, body = "304 Not Modified", nil
	}
	head := fmt.Sprintf("HTTP/1.1 %s\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\n"+
		"Cache-Control: public, max-age=%d\r\nETag: %s\r\nConnection: close\r\n\r\n", status, len(body), iconMaxAge, p.etag)
	_, err := io.WriteString(c, head)
	if err == nil && method != "HEAD" {
		_, err = c.Write(body)
	}
	if err != nil {
		h.Log.Logf(who, "%s %s: %v", peer, logging.ErrName(err), err)
		return
	}
	h.Log.Logf(who, "%s %s the picture pack -> %s, %d bytes", peer, method, status, len(body))
}

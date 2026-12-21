package webui

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"strings"
	"sync"

	"github.com/iotku/mumzic/messages"
	"github.com/iotku/mumzic/youtubedl"
	"github.com/nfnt/resize"
)

// coverCache caches the cover art for the most recently requested track.
type coverCache struct {
	mu   sync.Mutex
	path string
	data []byte
	err  error
}

func (c *coverCache) get(path string, load func(string) ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path == path && (c.data != nil || c.err != nil) {
		return c.data, c.err
	}
	c.path = path
	c.data, c.err = load(path)
	return c.data, c.err
}

// loadCover finds cover art for a local file (embedded tag or folder image) or a yt-dlp URL (thumbnail),
// returning a JPEG scaled to at most 320px tall.
func loadCover(path string) ([]byte, error) {
	var img image.Image
	var err error
	if strings.HasPrefix(path, "http") {
		if !youtubedl.IsWhiteListedURL(path) {
			return nil, errors.New("not whitelisted")
		}
		img, err = youtubedl.GetYtDLThumbnail(path)
	} else {
		img, err = messages.GetEmbdedImage(path)
		if err != nil {
			img, err = messages.DecodeImage(messages.FindCoverArtPath(path))
		}
	}
	if err != nil {
		return nil, err
	}
	if img.Bounds().Dy() > 320 {
		img = resize.Resize(0, 320, img, resize.Lanczos3)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

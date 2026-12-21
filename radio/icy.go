package radio

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrPlaylistStream indicates the URL returned a playlist/HLS manifest rather than a raw audio stream.
var ErrPlaylistStream = errors.New("stream is a playlist/manifest")

var streamHTTPClient = &http.Client{
	Transport: &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	},
}

// OpenStream connects to an HTTP(S) radio stream with `Icy-MetaData: 1` and returns an io.ReadCloser
// yielding pure audio bytes (with ICY metadata blocks stripped). Whenever the stream announces a new
// non-empty StreamTitle, onTrack is invoked.
func OpenStream(ctx context.Context, streamURL string, onTrack func(title string)) (io.ReadCloser, error) {
	reqCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, streamURL, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Icy-MetaData", "1")
	req.Header.Set("User-Agent", "mumzic/1.0")

	resp, err := streamHTTPClient.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		cancel()
		return nil, errors.New("stream returned HTTP " + strconv.Itoa(resp.StatusCode))
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "mpegurl") || strings.Contains(ct, "x-scpls") {
		resp.Body.Close()
		cancel()
		return nil, ErrPlaylistStream
	}

	metaint, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("icy-metaint")))
	return &icyReader{
		body:      resp.Body,
		cancel:    cancel,
		metaint:   metaint,
		remaining: metaint,
		onTrack:   onTrack,
	}, nil
}

type icyReader struct {
	body      io.ReadCloser
	cancel    context.CancelFunc
	metaint   int
	remaining int
	lastTitle string
	onTrack   func(string)
}

func (r *icyReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.metaint <= 0 {
		return r.body.Read(p)
	}

	if r.remaining == 0 {
		if err := r.readMetaBlock(); err != nil {
			return 0, err
		}
		r.remaining = r.metaint
	}

	toRead := len(p)
	if toRead > r.remaining {
		toRead = r.remaining
	}
	n, err := r.body.Read(p[:toRead])
	r.remaining -= n
	return n, err
}

func (r *icyReader) readMetaBlock() error {
	var lenBuf [1]byte
	if _, err := io.ReadFull(r.body, lenBuf[:]); err != nil {
		return err
	}
	metaLen := int(lenBuf[0]) * 16
	if metaLen == 0 {
		return nil
	}
	metaBuf := make([]byte, metaLen)
	if _, err := io.ReadFull(r.body, metaBuf); err != nil {
		return err
	}
	title := ParseStreamTitle(metaBuf)
	if title != "" && title != r.lastTitle {
		r.lastTitle = title
		if r.onTrack != nil {
			r.onTrack(title)
		}
	}
	return nil
}

func (r *icyReader) Close() error {
	r.cancel()
	return r.body.Close()
}

// ParseStreamTitle extracts the StreamTitle value from an ICY metadata block.
func ParseStreamTitle(raw []byte) string {
	s := strings.TrimRight(string(raw), "\x00 ")
	const prefix = "StreamTitle='"
	idx := strings.Index(s, prefix)
	if idx < 0 {
		return ""
	}
	rest := s[idx+len(prefix):]
	if end := strings.Index(rest, "';"); end >= 0 {
		return strings.TrimSpace(rest[:end])
	}
	return strings.TrimSpace(strings.TrimSuffix(rest, "'"))
}

package radio

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseStreamTitle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"StreamTitle='Artist - Song Title';StreamUrl='https://x';\x00\x00", "Artist - Song Title"},
		{"StreamTitle='It's Working';StreamUrl='';", "It's Working"},
		{"StreamTitle='Only Title'", "Only Title"},
		{"StreamTitle='';", ""},
		{"NoTitleHere='abc';", ""},
	}
	for _, c := range cases {
		if got := ParseStreamTitle([]byte(c.in)); got != c.want {
			t.Errorf("ParseStreamTitle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func makeICYBlock(meta string) []byte {
	if meta == "" {
		return []byte{0}
	}
	padded := (len(meta) + 15) / 16 * 16
	buf := make([]byte, 1+padded)
	buf[0] = byte(padded / 16)
	copy(buf[1:], meta)
	return buf
}

func TestOpenStreamICYMetadata(t *testing.T) {
	var payload bytes.Buffer
	payload.WriteString("AUDIO1") // 6 bytes (metaint=6)
	payload.Write(makeICYBlock("StreamTitle='First Artist - Track 1';"))
	payload.WriteString("AUDIO2")
	payload.Write(makeICYBlock("StreamTitle='First Artist - Track 1';")) // duplicate, ignored
	payload.WriteString("AUDIO3")
	payload.Write(makeICYBlock("")) // empty block
	payload.WriteString("AUDIO4")
	payload.Write(makeICYBlock("StreamTitle='Second Artist - Track 2';"))
	payload.WriteString("END")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Icy-MetaData") != "1" {
			t.Errorf("missing Icy-MetaData header")
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("icy-metaint", "6")
		_, _ = w.Write(payload.Bytes())
	}))
	defer srv.Close()

	var titles []string
	r, err := OpenStream(context.Background(), srv.URL, func(title string) {
		titles = append(titles, title)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	audio, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if string(audio) != "AUDIO1AUDIO2AUDIO3AUDIO4END" {
		t.Fatalf("unexpected audio bytes: %q", string(audio))
	}
	want := []string{"First Artist - Track 1", "Second Artist - Track 2"}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Fatalf("got titles %v, want %v", titles, want)
	}
}

func TestOpenStreamPlaylistFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprintln(w, "#EXTM3U")
	}))
	defer srv.Close()

	_, err := OpenStream(context.Background(), srv.URL, nil)
	if err != ErrPlaylistStream {
		t.Fatalf("expected ErrPlaylistStream, got %v", err)
	}
}

package youtubedl

import (
	"bufio"
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

//go:embed whitelist-test.txt
var whitelistExample string

func loadWhitelist(t *testing.T, whitelist string) {
	t.Helper()
	previous := allowedURLs
	t.Cleanup(func() { allowedURLs = previous })
	if err := scanURLPrefixes(bufio.NewScanner(strings.NewReader(whitelist))); err != nil {
		t.Fatal(err)
	}
}

func TestIsWhiteListedURL(t *testing.T) {
	const custom = `# comment
https://youtube.com
https://soundcloud.com/artist
https://www.youtube.com/watch?v=
https://user@evil.com/
ftp://evil.com/
evil.com
https://
`
	tests := []struct {
		name      string
		whitelist string
		url       string
		expected  bool
	}{
		{"video", whitelistExample, "https://www.youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"short link", whitelistExample, "https://youtu.be/dQw4w9WgXcQ", true},
		{"host case", whitelistExample, "https://WWW.YouTube.com/watch?v=dQw4w9WgXcQ", true},
		{"other host", whitelistExample, "https://notyoutube.com/watch?v=qwqwdqwd", false},
		{"other scheme", whitelistExample, "http://www.youtube.com/watch?v=dQw4w9WgXcQ", false},
		{"other port", whitelistExample, "https://www.youtube.com:8443/", false},
		{"uppercase scheme, other host", whitelistExample, "HTTP://127.0.0.1/", false},
		{"no scheme", whitelistExample, "//www.youtube.com/", false},
		{"credentials", whitelistExample, "https://www.youtube.com@evil.com/", false},
		{"credentials on allowed host", whitelistExample, "https://evil.com@www.youtube.com/", false},
		{"backslash", whitelistExample, `https://www.youtube.com\@evil.com/`, false},
		{"empty", whitelistExample, "", false},
		{"empty whitelist", "", "https://www.youtube.com/", false},

		{"no slash", custom, "https://youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"no slash, suffixed host", custom, "https://youtube.com.evil.com/", false},
		{"no slash, credentials", custom, "https://youtube.com@evil.com/", false},
		{"path", custom, "https://soundcloud.com/artist", true},
		{"below path", custom, "https://soundcloud.com/artist/track", true},
		{"partial segment", custom, "https://soundcloud.com/artist2/track", false},
		{"traversal", custom, "https://soundcloud.com/artist/../other", false},
		{"encoded traversal", custom, "https://soundcloud.com/artist/%2e%2e/other", false},
		{"query prefix", custom, "https://www.youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"outside query prefix", custom, "https://www.youtube.com/playlist?list=x", false},
		{"invalid entries ignored", custom, "https://evil.com/", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loadWhitelist(t, tt.whitelist)
			if got := IsWhiteListedURL(tt.url); got != tt.expected {
				t.Errorf("IsWhiteListedURL(%q) = %v, want %v", tt.url, got, tt.expected)
			}
		})
	}
}

// fakeYtDLP puts a shell script in place of yt-dlp
func fakeYtDLP(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// yt-dlp fetches any URL it is handed, so queries must always reach it as an explicit search.
func TestSearchYouTubeNeverPassesURL(t *testing.T) {
	loadWhitelist(t, whitelistExample)

	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("ARGS_FILE", argsFile)
	fakeYtDLP(t, "printf '%s\\n' \"$@\" > \"$ARGS_FILE\"\necho dQw4w9WgXcQ")

	for _, query := range []string{"some song", "HTTP://127.0.0.1/x", "//127.0.0.1/x", "scsearch1:test", "--exec"} {
		if _, err := SearchYouTube(query); err != nil {
			t.Fatalf("SearchYouTube(%q): %v", query, err)
		}
		output, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(strings.TrimSpace(string(output)), "\n")
		if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != "ytsearch1:"+query {
			t.Errorf("SearchYouTube(%q) ran yt-dlp with %q", query, args)
		}
	}
}

func TestSearchYouTubeRejectsUnexpectedOutput(t *testing.T) {
	loadWhitelist(t, whitelistExample)
	for _, output := range []string{"", "not a video id", "UCuAXFkgsw1L7xaCfnd5JJOw"} {
		fakeYtDLP(t, "echo '"+output+"'")
		if got, err := SearchYouTube("song"); err == nil {
			t.Errorf("output %q was accepted as %q", output, got)
		}
	}
}

func TestIsURL(t *testing.T) {
	tests := map[string]bool{
		"https://youtu.be/x":  true,
		"HTTP://127.0.0.1/x":  true,
		"//127.0.0.1/x":       true,
		"file:///etc/passwd":  true,
		"Nirvana: Lithium":    false,
		"Radioactive":         false,
		"AC/DC // live":       false,
		"http status 200":     false,
		"ytsearch50:whatever": false,
	}
	for text, expected := range tests {
		if got := IsURL(text); got != expected {
			t.Errorf("IsURL(%q) = %v, want %v", text, got, expected)
		}
	}
}

func TestGetYtDLTitleUsesFirstLine(t *testing.T) {
	fakeYtDLP(t, "printf 'First\\nSecond\\n'")
	if got, err := GetYtDLTitle("https://youtu.be/x"); err != nil || got != "First" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestLookupTimeout(t *testing.T) {
	previous := lookupTimeout
	lookupTimeout = 100 * time.Millisecond
	t.Cleanup(func() { lookupTimeout = previous })

	// sleep is a child which outlives the killed shell and keeps its output open
	fakeYtDLP(t, "sleep 20")
	start := time.Now()
	if _, err := GetYtDLTitle("https://youtu.be/x"); err == nil {
		t.Error("expected a timeout")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("took %v", elapsed)
	}
}

func TestReload(t *testing.T) {
	loadWhitelist(t, whitelistExample)

	// A line longer than the scanner allows fails the reload, which must keep the existing entries
	broken := "https://evil.com/\n" + strings.Repeat("a", bufio.MaxScanTokenSize+1)
	if err := scanURLPrefixes(bufio.NewScanner(strings.NewReader(broken))); err == nil {
		t.Error("expected an error")
	}
	if !IsWhiteListedURL("https://youtu.be/x") || IsWhiteListedURL("https://evil.com/") {
		t.Error("failed reload changed the whitelist")
	}

	// Reloading must never cause a valid URL to be refused
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			_ = scanURLPrefixes(bufio.NewScanner(strings.NewReader(whitelistExample)))
		}
	}()
	for {
		select {
		case <-done:
			return
		default:
			if !IsWhiteListedURL("https://youtu.be/x") {
				t.Fatal("valid URL refused during reload")
			}
		}
	}
}

func TestDownloadImage(t *testing.T) {
	var small, huge bytes.Buffer
	if err := png.Encode(&small, image.NewGray(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&huge, image.NewGray(image.Rect(0, 0, 5000, 5000))); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/small":
			_, _ = w.Write(small.Bytes())
		case "/huge":
			_, _ = w.Write(huge.Bytes())
		case "/long":
			_, _ = w.Write(make([]byte, maxThumbnailBytes+1))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	if _, err := downloadImage(server.URL + "/small"); err != nil {
		t.Error(err)
	}
	for _, path := range []string{"/huge", "/long", "/missing"} {
		if _, err := downloadImage(server.URL + path); err == nil {
			t.Errorf("%s was accepted", path)
		}
	}
}

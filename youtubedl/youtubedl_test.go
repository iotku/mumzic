package youtubedl

import (
	"bufio"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

// yt-dlp fetches any URL it is handed, so queries must always reach it as an explicit search.
func TestSearchYouTubeNeverPassesURL(t *testing.T) {
	loadWhitelist(t, whitelistExample)

	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\necho dQw4w9WgXcQ\n"
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ARGS_FILE", argsFile)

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

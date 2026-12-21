package youtubedl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"strings"

	"github.com/iotku/mumzic/helper"
)

// MaxPlaylistEntries limits how many entries are resolved from a single playlist.
const MaxPlaylistEntries = 500

// PlaylistEntry is a single resolved item from a yt-dlp playlist, search or URL.
type PlaylistEntry struct {
	URL      string  `json:"url"`
	Title    string  `json:"title"`
	Duration float64 `json:"duration,omitempty"`
}

type flatEntry struct {
	Type       string  `json:"_type"`
	ID         string  `json:"id"`
	URL        string  `json:"url"`
	WebpageURL string  `json:"webpage_url"`
	Title      string  `json:"title"`
	IEKey      string  `json:"ie_key"`
	Extractor  string  `json:"extractor_key"`
	Duration   float64 `json:"duration"`
}

// parseFlatPlaylistJSON parses the line delimited JSON output of `yt-dlp --flat-playlist --dump-json`.
func parseFlatPlaylistJSON(data []byte) ([]PlaylistEntry, error) {
	var out []PlaylistEntry
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024) // full info JSON for single videos can be large
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var e flatEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return out, errors.New("failed to parse yt-dlp output: " + err.Error())
		}

		title := strings.TrimSpace(e.Title)
		if title == "[Deleted video]" || title == "[Private video]" {
			continue
		}

		var url string
		switch {
		case strings.HasPrefix(e.WebpageURL, "http"):
			url = e.WebpageURL
		case strings.HasPrefix(e.URL, "http"):
			url = e.URL
		case e.ID != "" && (strings.EqualFold(e.IEKey, "Youtube") || strings.EqualFold(e.Extractor, "Youtube")):
			url = "https://www.youtube.com/watch?v=" + e.ID
		}
		if url == "" {
			continue
		}
		if title == "" {
			title = url
		}
		out = append(out, PlaylistEntry{URL: url, Title: title, Duration: e.Duration})
	}
	return out, scanner.Err()
}

// ResolveYtDL resolves a whitelisted URL (single video or playlist) or a plain-text YouTube search query into a list
// of playable entries. Search queries return up to searchResults results.
func ResolveYtDL(ctx context.Context, input string, searchResults int) ([]PlaylistEntry, error) {
	input = strings.TrimSpace(helper.StripHTMLTags(input))
	if input == "" {
		return nil, errors.New("empty URL or search query")
	}

	var target string
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		if !IsWhiteListedURL(input) {
			return nil, errors.New("URL doesn't meet whitelist")
		}
		target = input
	} else {
		if !IsWhiteListedURL("https://www.youtube.com/") {
			return nil, errors.New("YouTube is not whitelisted, only URLs can be used")
		}
		if searchResults <= 0 {
			searchResults = 10
		}
		target = "ytsearch" + strconv.Itoa(searchResults) + ":" + input
	}

	// #nosec G204 -- target is whitelisted or a ytsearch query, '--' prevents argument injection
	cmd := exec.CommandContext(ctx, "yt-dlp", "--flat-playlist", "--dump-json", "--no-warnings",
		"--playlist-end", strconv.Itoa(MaxPlaylistEntries), "--", target)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	entries, parseErr := parseFlatPlaylistJSON(stdout.Bytes())
	if len(entries) > 0 {
		return entries, nil // partial failures (e.g. unavailable videos) are fine
	}
	if runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		if msg == "" {
			msg = runErr.Error()
		}
		return nil, errors.New("yt-dlp failed: " + msg)
	}
	if parseErr != nil {
		return nil, parseErr
	}
	return nil, errors.New("no playable entries found")
}

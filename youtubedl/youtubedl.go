package youtubedl

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"layeh.com/gumble/gumbleffmpeg"
)

const (
	maxThumbnailBytes  = 5 << 20
	maxThumbnailPixels = 4096 * 4096
	maxErrorOutput     = 1000 // how much of the end of yt-dlp's error output to log
)

// How long to wait for yt-dlp to look up information about a track
var lookupTimeout = 30 * time.Second

var httpClient = &http.Client{Timeout: 10 * time.Second}

// allowedURLs holds the parsed whitelist entries, which may be reloaded while other commands are reading them
var allowedURLs []*url.URL
var allowedURLsMu sync.RWMutex
var whitelistFile = "whitelist.txt"

var (
	urlLike = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*:)?//`)
	videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
)

func init() {
	err := LoadAllowedURLPrefixesFromFile()
	if err != nil {
		log.Printf("failed to load allowed URLs: %v", err)
	}
}

// LoadAllowedURLPrefixesFromFile loads prefixes from each line of a provided txt file
func LoadAllowedURLPrefixesFromFile() error {
	f, err := os.Open(whitelistFile) // #nosec G304 - Internal Helper method
	if err != nil {
		return err
	}
	defer f.Close()

	return scanURLPrefixes(bufio.NewScanner(f))
}

func scanURLPrefixes(scanner *bufio.Scanner) error {
	var allowed []*url.URL
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") { // Ignore # comments
			continue
		}

		entry, err := parseHTTPURL(line)
		if err != nil {
			log.Printf("Ignoring invalid %s entry %q: %v", whitelistFile, line, err) // #nosec G706
			continue
		}
		allowed = append(allowed, entry)
	}

	if err := scanner.Err(); err != nil {
		return err // keep the previous whitelist rather than applying part of the new one
	}

	allowedURLsMu.Lock()
	allowedURLs = allowed
	allowedURLsMu.Unlock()
	log.Printf("Allowed URLs: %v", allowed)
	return nil
}

// parseHTTPURL parses an absolute http(s) URL, rejecting forms which could disguise the real destination
func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("must start with http:// or https://")
	}
	if u.Host == "" {
		return nil, errors.New("missing host")
	}
	if u.User != nil {
		return nil, errors.New("credentials are not allowed")
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == ".." {
			return nil, errors.New("path must not contain ..")
		}
	}
	return u, nil
}

// IsURL returns true if text looks like a URL of any scheme, as opposed to a search or track ID
func IsURL(text string) bool {
	return urlLike.MatchString(text)
}

// IsWhiteListedURL returns true if the URL has the same scheme and host as a whitelist entry, and is at or below its path
func IsWhiteListedURL(rawURL string) bool {
	allowedURLsMu.RLock()
	allowed := allowedURLs // never modified in place, only replaced
	allowedURLsMu.RUnlock()

	if len(allowed) == 0 {
		log.Println("IsWhiteListedURL was called, but there are no allowed URLs")
		return false
	}

	target, err := parseHTTPURL(rawURL)
	if err != nil {
		return false
	}

	for _, entry := range allowed {
		if target.Scheme == entry.Scheme && strings.EqualFold(target.Host, entry.Host) &&
			hasURIPrefix(target.RequestURI(), entry.RequestURI()) {
			return true
		}
	}
	return false
}

// hasURIPrefix is a prefix match which doesn't stop midway through a path segment, so /artist won't match /artist2.
// Prefixes containing a query (/watch?v=) match as is.
func hasURIPrefix(uri, prefix string) bool {
	rest, ok := strings.CutPrefix(uri, prefix)
	if !ok {
		return false
	}
	return rest == "" || strings.HasSuffix(prefix, "/") || strings.Contains(prefix, "?") ||
		rest[0] == '/' || rest[0] == '?'
}

// SearchYouTube searches for a video on YouTube using yt-dlp and returns the first result URL
func SearchYouTube(query string) (string, error) {
	if !IsWhiteListedURL("https://www.youtube.com/") {
		return "", errors.New("YouTube is not whitelisted")
	}
	// The explicit ytsearch1: prefix forces a search. --default-search would still fetch a query that is a URL,
	// bypassing the whitelist.
	id, err := lookup("ytsearch1:"+query, "--get-id")
	if err != nil {
		return "", errors.New("YouTube search failed for: " + query)
	}
	if !videoID.MatchString(id) {
		return "", errors.New("YouTube search found no results")
	}

	// Convert video ID to full YouTube URL
	return "https://www.youtube.com/watch?v=" + id, nil
}

// GetYtDLTitle returns the title for a URL, or an error if yt-dlp can't find anything playable there
func GetYtDLTitle(url string) (string, error) {
	title, err := lookup(url, "-e")
	if err != nil {
		return url, errors.New("YDL failed to get title for: " + url)
	}
	if title == "" {
		return url, nil
	}
	return title, nil
}

func GetYtDLSource(url string) gumbleffmpeg.Source {
	return gumbleffmpeg.SourceExec("yt-dlp", "--no-playlist", "--playlist-items", "1", "-f", "bestaudio/best", "-q", "-o", "-", "--", url)
}

// lookup asks yt-dlp for a single piece of information about target and returns the first line of its answer.
// Only the first item of playlists and channels is considered, as listing all of them can take a very long time.
func lookup(target string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()

	args = append([]string{"--no-playlist", "--playlist-items", "1", "--socket-timeout", "10"}, args...)
	args = append(args, "--", target)
	// #nosec G204 -- target is a whitelisted URL or explicit search and '--' prevents argument injection
	ytDL := exec.CommandContext(ctx, "yt-dlp", args...)
	ytDL.WaitDelay = 2 * time.Second // children of yt-dlp may keep the output open after it was killed
	var output, errOutput bytes.Buffer
	ytDL.Stdout = &output
	ytDL.Stderr = &errOutput

	if err := ytDL.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		message := errOutput.Bytes()
		if len(message) > maxErrorOutput {
			message = message[len(message)-maxErrorOutput:]
		}
		log.Printf("[error] yt-dlp failed for %q: %v: %s", target, err, message) // #nosec G706
		return "", err
	}

	line, _, _ := strings.Cut(strings.TrimSpace(output.String()), "\n")
	return strings.TrimSpace(line), nil
}

// GetYtDLThumbnail fetches the thumbnail for a URL and returns the decoded image
func GetYtDLThumbnail(url string) (image.Image, error) {
	thumbnailURL, err := lookup(url, "--get-thumbnail")
	if err != nil {
		return nil, fmt.Errorf("yt-dlp failed to get thumbnail URL for %s: %w", url, err)
	}
	if thumbnailURL == "" {
		return nil, errors.New("no thumbnail URL found for " + url)
	}

	// We can't decode WebP, but YouTube thumbnails often have a JPEG version available
	if strings.Contains(thumbnailURL, ".webp") {
		jpegURL := strings.Replace(thumbnailURL, ".webp", ".jpg", 1)
		jpegURL = strings.Replace(jpegURL, "_webp", "", 1)
		if img, err := downloadImage(jpegURL); err == nil {
			return img, nil
		}
	}

	return downloadImage(thumbnailURL)
}

// downloadImage fetches and decodes an image, refusing any which would take an unreasonable amount of memory
func downloadImage(url string) (image.Image, error) {
	resp, err := httpClient.Get(url) // #nosec G107 -- from yt-dlp for a whitelisted URL
	if err != nil {
		return nil, fmt.Errorf("failed to download thumbnail: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("failed to download thumbnail, status: " + resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxThumbnailBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to download thumbnail: %w", err)
	}
	if len(data) > maxThumbnailBytes {
		return nil, errors.New("thumbnail file is too large")
	}

	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to decode thumbnail: %w", err)
	}
	if int64(config.Width)*int64(config.Height) > maxThumbnailPixels {
		return nil, errors.New("thumbnail dimensions are too large")
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to decode thumbnail: %w", err)
	}
	return img, nil
}

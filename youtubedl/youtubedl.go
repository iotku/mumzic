package youtubedl

import (
	"bufio"
	"bytes"
	_ "embed"
	"errors"
	"image"
	_ "image/png"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"layeh.com/gumble/gumbleffmpeg"
)

// allowedURLs holds the parsed whitelist entries
var allowedURLs []*url.URL
var whitelistFile = "whitelist.txt"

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

	allowedURLs = allowed
	log.Printf("Allowed URLs: %v", allowedURLs)
	return scanner.Err()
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

// IsWhiteListedURL returns true if the URL has the same scheme and host as a whitelist entry, and is at or below its path
func IsWhiteListedURL(rawURL string) bool {
	if len(allowedURLs) == 0 {
		log.Println("IsWhiteListedURL was called, but there are no allowed URLs")
		return false
	}

	target, err := parseHTTPURL(rawURL)
	if err != nil {
		return false
	}

	for _, entry := range allowedURLs {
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
	// #nosec G204 -- '--' prevents argument injection
	ytDL := exec.Command("yt-dlp", "--no-playlist", "--get-id", "--", "ytsearch1:"+query)
	var output bytes.Buffer
	ytDL.Stdout = &output
	err := ytDL.Run()
	if err != nil {
		return "", errors.New("YouTube search failed for: " + query)
	}

	videoID := strings.TrimSpace(output.String())
	if videoID == "" {
		return "", errors.New("YouTube search found no results")
	}

	// Convert video ID to full YouTube URL
	return "https://www.youtube.com/watch?v=" + videoID, nil
}

func GetYtDLTitle(url string) (string, error) {
	// #nosec G204 -- URL is strictly validated and '--' prevents argument injection
	ytDL := exec.Command("yt-dlp", "--no-playlist", "-e", "--", url)
	var output bytes.Buffer
	ytDL.Stdout = &output
	err := ytDL.Run()
	if err != nil {
		return url, errors.New("YDL failed to get title for: " + url)
	}
	return output.String(), nil
}

func GetYtDLSource(url string) gumbleffmpeg.Source {
	return gumbleffmpeg.SourceExec("yt-dlp", "--no-playlist", "-f", "bestaudio", "--rm-cache-dir", "-q", "-o", "-", "--", url)
}

// GetYtDLThumbnail fetches the thumbnail for a YouTube video and returns it as base64-encoded data
func GetYtDLThumbnail(url string) (image.Image, error) {
	// get the thumbnail URL using yt-dlp
	// #nosec G204 -- URL is strictly validated and '--' prevents argument injection
	ytDL := exec.Command("yt-dlp", "--no-playlist", "--get-thumbnail", "--", url)
	var output bytes.Buffer
	ytDL.Stdout = &output
	err := ytDL.Run()
	if err != nil {
		return nil, errors.New("Youtube-DL failed to get thumbnail URL for " + url + ": " + err.Error())
	}

	thumbnailURL := strings.TrimSpace(output.String())
	if thumbnailURL == "" {
		return nil, errors.New("No thumbnail URL found for " + url)
	}

	// If the URL is WebP, try to get a JPEG version instead
	if strings.Contains(thumbnailURL, ".webp") {
		// Try to get a different thumbnail format by modifying the URL
		// YouTube thumbnails often have multiple formats available
		jpegURL := strings.Replace(thumbnailURL, ".webp", ".jpg", 1)
		jpegURL = strings.Replace(jpegURL, "_webp", "", 1)

		// Test if the JPEG URL exists
		// #nosec G107 -- thumbnailURL is from yt-dlp for a whitelisted video, considered safe
		resp, err := http.Head(jpegURL)
		if err == nil && resp.StatusCode == http.StatusOK {
			thumbnailURL = jpegURL
		}
	}

	// Download the thumbnail
	// #nosec G107
	resp, err := http.Get(thumbnailURL)
	if err != nil {
		return nil, errors.New("Failed to download thumbnail from " + thumbnailURL + ": " + err.Error())
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("Failed to download thumbnail, status: " + strconv.Itoa(resp.StatusCode))
	}

	// Decode the image
	img, _, err := image.Decode(resp.Body)
	if err != nil {
		return nil, errors.New("Failed to decode thumbnail image: " + err.Error())
	}

	return img, nil
}

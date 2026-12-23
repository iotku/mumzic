package playlist

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
)

const directory = "playlists" // Directory for saving/loading playlists, inside of the data directory

// Track is something which can be played
type Track struct {
	Path  string // Filesystem path or URL
	Human string // "Human Friendly" title
}

type state int

const (
	pending  state = iota // hasn't been played yet
	started               // is playing, or was stopped before its end
	finished              // played until its end or was skipped
)

// List is a queue of tracks beginning with the current one, which remains until there is another to take its place.
// It's not safe for concurrent use, playback.Player takes care of that.
type List struct {
	tracks []Track
	state  state // of the current track
}

// Current returns the current track, or false if the playlist is empty.
func (list *List) Current() (Track, bool) {
	if len(list.tracks) == 0 {
		return Track{}, false
	}
	return list.tracks[0], true
}

// Remaining returns the tracks which haven't finished playing.
func (list *List) Remaining() []Track {
	tracks := list.tracks
	if list.state == finished && len(tracks) > 0 {
		tracks = tracks[1:]
	}
	return append([]Track(nil), tracks...)
}

// Upcoming returns how many tracks there are after the current one.
func (list *List) Upcoming() int {
	return max(len(list.tracks)-1, 0)
}

// IsPending returns whether the current track hasn't been played yet.
func (list *List) IsPending() bool {
	return len(list.tracks) > 0 && list.state == pending
}

// IsFinished returns whether the current track was played until its end or skipped.
func (list *List) IsFinished() bool {
	return len(list.tracks) > 0 && list.state == finished
}

// MarkStarted notes that the current track is being played.
func (list *List) MarkStarted() {
	list.state = started
}

// MarkFinished notes that the current track is done.
func (list *List) MarkFinished() {
	list.state = finished
}

// Add adds tracks to the end of the playlist.
func (list *List) Add(tracks ...Track) {
	list.insert(len(list.tracks), tracks...)
}

// AddNext adds a track to play directly after the current one.
func (list *List) AddNext(track Track) {
	list.insert(min(1, len(list.tracks)), track)
}

// Interrupt makes track the current one. The previous one is replaced, unless it hasn't been played yet.
func (list *List) Interrupt(track Track) {
	if len(list.tracks) > 0 && list.state != pending {
		list.tracks = list.tracks[1:]
	}
	list.insert(0, track)
	list.state = pending
}

func (list *List) insert(index int, tracks ...Track) {
	if len(list.tracks) == 0 {
		list.state = pending
	}
	combined := make([]Track, 0, len(list.tracks)+len(tracks))
	combined = append(combined, list.tracks[:index]...)
	combined = append(combined, tracks...)
	list.tracks = append(combined, list.tracks[index:]...)
}

// Skip moves forward by amount and returns how many tracks were skipped. When there are less than that, it only moves
// forward by one, so a typo doesn't throw away the whole playlist.
func (list *List) Skip(amount int) int {
	if amount < 1 || list.Upcoming() == 0 {
		return 0
	}
	if amount > list.Upcoming() {
		amount = 1
	}
	list.tracks = list.tracks[amount:]
	list.state = pending
	return amount
}

// Save writes the remaining tracks to disk, to be restored by Load. hostname is considered a trusted source.
func (list *List) Save(dataDir, hostname string) error {
	saved := [][]string{}
	for _, track := range list.Remaining() {
		saved = append(saved, []string{track.Path, track.Human})
	}
	output, err := json.Marshal(saved)
	if err != nil {
		return fmt.Errorf("saving playlist: %w", err)
	}

	dir := filepath.Join(dataDir, directory)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("saving playlist: %w", err)
	}

	// Replace the file as a whole, so we're never left with half of a playlist
	path := filepath.Join(dir, hostname)
	if err := os.WriteFile(path+".tmp", output, 0600); err != nil {
		return fmt.Errorf("saving playlist: %w", err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("saving playlist: %w", err)
	}
	return nil
}

// Load replaces the playlist with the one written by Save, if there is any.
func (list *List) Load(dataDir, hostname string) error {
	file, err := os.ReadFile(filepath.Join(dataDir, directory, hostname)) // #nosec G304 -- hostname considered trusted source
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("loading playlist: %w", err)
	}

	var saved [][]string
	if err := json.Unmarshal(file, &saved); err != nil {
		return fmt.Errorf("loading playlist: %w", err)
	}

	var tracks []Track
	for _, entry := range saved {
		if len(entry) != 2 {
			return fmt.Errorf("loading playlist: invalid entry %q", entry)
		}
		tracks = append(tracks, Track{Path: entry[0], Human: entry[1]})
	}
	log.Printf("Restored %d tracks from the previous playlist.\n", len(tracks))
	*list = List{tracks: tracks}
	return nil
}

// Resolve finds the track for a filesystem ID, whitelisted URL or YouTube search. This may take several seconds.
func Resolve(arg string) (Track, error) {
	if arg == "" {
		return Track{}, errors.New("no ID, URL or search provided")
	}

	if youtubedl.IsURL(arg) {
		if !youtubedl.IsWhiteListedURL(arg) {
			return Track{}, errors.New("URL doesn't meet whitelist")
		}
		human, err := youtubedl.GetYtDLTitle(arg)
		if err != nil {
			return Track{}, err
		}
		return Track{Path: arg, Human: human}, nil
	}

	if id, err := strconv.Atoi(arg); err == nil {
		return ByID(id)
	}

	url, err := youtubedl.SearchYouTube(arg)
	if err != nil {
		return Track{}, err
	}
	human, err := youtubedl.GetYtDLTitle(url)
	if err != nil {
		human = arg // It may still play, so don't give up on it yet
	}
	return Track{Path: url, Human: human}, nil
}

// ByID returns the local track with the given ID.
func ByID(id int) (Track, error) {
	human, path, err := search.GetTrackById(id)
	if err != nil {
		return Track{}, err
	}
	if path == "" {
		return Track{}, fmt.Errorf("ID %d not found", id)
	}
	return Track{Path: path, Human: human}, nil
}

// Random returns up to amount random local tracks.
func Random(amount int) ([]Track, error) {
	ids, err := search.GetRandomTrackIDs(amount)
	if err != nil {
		return nil, err
	}
	var tracks []Track
	for _, id := range ids {
		track, err := ByID(id)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, track)
	}
	return tracks, nil
}

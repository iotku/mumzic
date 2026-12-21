package playlist

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
)

const Directory = "playlists/" // Directory for saving/loading playlists

// List contains a 2D slice of "Human Friendly" titles and raw paths as well as its position along the playlist.
// Each element of Playlist is a []string{path, human}.
//
// All methods are safe for concurrent use. Direct access to the Playlist / Position fields is not synchronized
// and should be avoided outside of this package.
type List struct {
	Playlist [][]string
	Position int

	mu sync.RWMutex
}

// Entry is a single queueable item.
type Entry struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// Item is a snapshot of a queued item, used for displaying the queue.
type Item struct {
	Index     int    `json:"index"` // absolute index within the playlist
	Path      string `json:"path"`
	Title     string `json:"title"`
	IsCurrent bool   `json:"is_current"`
	Source    string `json:"source"` // "local" or "ytdlp"
}

// ErrInvalidIndex is returned when a queue index is out of range.
var ErrInvalidIndex = errors.New("invalid queue index")

func (list *List) Save(hostname string) {
	list.mu.RLock()
	var saveList [][]string
	for i := list.Position; i < len(list.Playlist); i++ {
		saveList = append(saveList, list.Playlist[i])
	}
	list.mu.RUnlock()

	if saveList == nil {
		return
	}

	output, err := json.Marshal(saveList)
	if err != nil {
		log.Fatalln("failed to marshal playlist json")
	}

	if _, err := os.Stat(Directory); os.IsNotExist(err) {
		if err = os.Mkdir(Directory, 0700); err != nil {
			log.Fatalln("failed to create"+Directory+"directory:", err)
		}
	}
	if fileInfo, _ := os.Stat(Directory); !fileInfo.IsDir() {
		log.Fatalln("Playlist path, ", Directory, "is not a directory.")
	}

	if err := os.WriteFile(Directory+hostname, output, 0600); err != nil {
		log.Fatalln("Failed to write playlist file:", err.Error())
	}
}

func (list *List) Load(hostname string) {
	file, err := os.ReadFile(Directory + hostname) //#nosec G304 - hostname considered trusted source
	if err != nil {
		if !os.IsNotExist(err) {
			log.Println("failed to read playlist file:", err)
		}
		return
	}
	var pList [][]string
	if err = json.Unmarshal(file, &pList); err != nil {
		log.Fatalln("json Unmarshal failed", err.Error())
	}
	log.Println("Applying previous playlist file.")

	list.mu.Lock()
	list.Playlist = pList
	list.Position = 0
	list.mu.Unlock()
}

// --- internal helpers (caller must hold the lock) ---

func (list *List) hasNext() bool {
	return len(list.Playlist) > list.Position+1
}

func (list *List) currentPath() string {
	if list.Position < 0 || list.Position >= len(list.Playlist) {
		return ""
	}
	return list.Playlist[list.Position][0]
}

func (list *List) currentHuman() string {
	if list.Position < 0 || list.Position >= len(list.Playlist) {
		return ""
	}
	return list.Playlist[list.Position][1]
}

func (list *List) insertAfterCurrent(rows [][]string) {
	if len(list.Playlist) == 0 {
		list.Playlist = append(list.Playlist, rows...)
		list.Position = 0
		return
	}
	at := list.Position + 1
	newList := make([][]string, 0, len(list.Playlist)+len(rows))
	newList = append(newList, list.Playlist[:at]...)
	newList = append(newList, rows...)
	newList = append(newList, list.Playlist[at:]...)
	list.Playlist = newList
}

// --- public API ---

// GetCurrentPath gets the raw path for the current item in the playlist ("" if empty)
func (list *List) GetCurrentPath() string {
	list.mu.RLock()
	defer list.mu.RUnlock()
	return list.currentPath()
}

// GetCurrentHuman gets the "Human Friendly" title for the current item in the playlist ("" if empty)
func (list *List) GetCurrentHuman() string {
	list.mu.RLock()
	defer list.mu.RUnlock()
	return list.currentHuman()
}

func (list *List) GetNextHuman() string {
	list.mu.RLock()
	defer list.mu.RUnlock()
	if len(list.Playlist) == 0 {
		return ""
	} else if len(list.Playlist) == list.Position+1 {
		return list.Playlist[list.Position][1]
	}
	return list.Playlist[list.Position+1][1]
}

// GetList returns a list of items from the current to the end of the playlist
// Note: Older items aren't removed immediately however aren't guaranteed to remain forever.
func (list *List) GetList(max int) []string {
	list.mu.RLock()
	defer list.mu.RUnlock()
	var trackList []string
	for i := list.Position; i < list.Position+max && i < len(list.Playlist); i++ {
		trackList = append(trackList, list.Playlist[i][1])
	}
	return trackList
}

// HasNext returns true if there is another item remaining in the playlist
func (list *List) HasNext() bool {
	list.mu.RLock()
	defer list.mu.RUnlock()
	return list.hasNext()
}

// Next shifts the playlist position forward by one if there is at least one more item in the playlist remaining
func (list *List) Next() string {
	list.mu.Lock()
	defer list.mu.Unlock()
	if !list.hasNext() {
		return ""
	}
	list.Position++
	return list.currentPath()
}

// Skip moves the position by amount, generally this should be called by a playback.Player
func (list *List) Skip(amount int) string {
	list.mu.Lock()
	defer list.mu.Unlock()
	if len(list.Playlist)+amount < 0 || !list.hasNext() {
		return ""
	}

	if list.Position+amount >= len(list.Playlist) {
		amount = 1 // only skip one track
	}
	list.Position += amount
	if list.Position < 0 {
		list.Position = 0
	}
	return list.currentPath()
}

// Size returns an int of how many items the playlist contains
func (list *List) Size() int {
	list.mu.RLock()
	defer list.mu.RUnlock()
	return len(list.Playlist)
}

// GetPosition returns the current position within the playlist
func (list *List) GetPosition() int {
	list.mu.RLock()
	defer list.mu.RUnlock()
	return list.Position
}

// IsEmpty returns whether the playlist contains any elements.
func (list *List) IsEmpty() bool {
	return list.Size() == 0
}

// Count is the amount of songs enqueued on the playlist
func (list *List) Count() int {
	list.mu.RLock()
	defer list.mu.RUnlock()
	return len(list.Playlist) - list.Position
}

// AddToQueue ads either a filesystem ID or internet URL onto the Playlist queue. On success, it returns a human friendly
// title and err is nil. On failure (ID not found or not whitelisted URL) returns empty string "" and a respective error.
func (list *List) AddToQueue(path string) (string, error) {
	human, path, err := getHumanAndPath(path) // NOTE: we check for whitelist urls here
	if err != nil {
		return "", err
	} else if path == "" {
		return "", errors.New("nothing added. (Invalid ID?)")
	}

	list.pAdd(path, human)
	return human, nil
}

// AddNext adds a song to play directly after the current song in the Playlist
func (list *List) AddNext(arg string) error {
	human, path, err := getHumanAndPath(arg)
	if err != nil {
		return err
	}

	list.mu.Lock()
	defer list.mu.Unlock()
	if len(list.Playlist)-list.Position <= 1 || !list.hasNext() {
		list.Playlist = append(list.Playlist, []string{path, human})
		return nil
	}

	var newList [][]string
	newList = append(newList, list.Playlist[list.Position])
	newList = append(newList, []string{path, human})
	newList = append(newList, list.Playlist[list.Position+1:]...)

	// Copy New Playlist
	list.Playlist = newList
	list.Position = 0

	return nil
}

func getHumanAndPath(arg string) (human, path string, err error) {
	path = helper.StripHTMLTags(arg) // TODO: Might be redundant now that we Strip message beforehand
	if strings.HasPrefix(path, "http") && youtubedl.IsWhiteListedURL(path) {
		human, err = youtubedl.GetYtDLTitle(path)
		return
	} else if strings.HasPrefix(path, "http") {
		return "", "", errors.New("URL Doesn't meet whitelist")
	}

	// Try to parse as ID first
	if id, parseErr := strconv.Atoi(path); parseErr == nil {
		human, path = search.GetTrackById(id)
		if path != "" {
			return
		}
	}

	// If not a valid ID, try YouTube search
	path, err = youtubedl.SearchYouTube(arg)
	if err == nil {
		human, _ = youtubedl.GetYtDLTitle(path)
		return
	}

	return "", "", errors.New("id not found and search failed")
}

func (list *List) pAdd(path, human string) {
	list.mu.Lock()
	defer list.mu.Unlock()
	list.Playlist = append(list.Playlist, []string{path, human})
}

func (list *List) QueueID(trackID int) (human string) {
	human, path := search.GetTrackById(trackID)
	if path == "" {
		return ""
	}
	list.pAdd(path, human)

	return human
}

func toRows(entries []Entry) [][]string {
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		if e.Path == "" {
			continue
		}
		title := strings.TrimSpace(e.Title)
		if title == "" {
			title = e.Path
		}
		rows = append(rows, []string{e.Path, title})
	}
	return rows
}

// QueueEntries appends entries to the end of the playlist.
func (list *List) QueueEntries(entries []Entry) {
	rows := toRows(entries)
	list.mu.Lock()
	defer list.mu.Unlock()
	list.Playlist = append(list.Playlist, rows...)
}

// QueueEntriesNext inserts entries directly after the current item.
func (list *List) QueueEntriesNext(entries []Entry) {
	rows := toRows(entries)
	list.mu.Lock()
	defer list.mu.Unlock()
	list.insertAfterCurrent(rows)
}

// Snapshot returns a copy of the current and upcoming items (at most max items, max <= 0 means unlimited),
// the current position and the total number of items from the current position onward.
func (list *List) Snapshot(max int) (items []Item, position int, total int) {
	list.mu.RLock()
	defer list.mu.RUnlock()
	total = len(list.Playlist) - list.Position
	if total < 0 {
		total = 0
	}
	for i := list.Position; i < len(list.Playlist); i++ {
		if max > 0 && len(items) >= max {
			break
		}
		path := list.Playlist[i][0]
		source := "local"
		if strings.HasPrefix(path, "http") {
			source = "ytdlp"
		}
		items = append(items, Item{
			Index:     i,
			Path:      path,
			Title:     list.Playlist[i][1],
			IsCurrent: i == list.Position,
			Source:    source,
		})
	}
	return items, list.Position, total
}

// RemoveAt removes an upcoming item by its absolute index. The current item cannot be removed (skip it instead).
func (list *List) RemoveAt(index int) error {
	list.mu.Lock()
	defer list.mu.Unlock()
	if index <= list.Position || index >= len(list.Playlist) {
		if index == list.Position && index < len(list.Playlist) {
			return errors.New("cannot remove the current track, skip it instead")
		}
		return ErrInvalidIndex
	}
	list.Playlist = append(list.Playlist[:index], list.Playlist[index+1:]...)
	return nil
}

// Move reorders an upcoming item from one absolute index to another. Both indices must be upcoming items.
func (list *List) Move(from, to int) error {
	list.mu.Lock()
	defer list.mu.Unlock()
	n := len(list.Playlist)
	if from <= list.Position || to <= list.Position || from >= n || to >= n {
		return ErrInvalidIndex
	}
	if from == to {
		return nil
	}
	row := list.Playlist[from]
	list.Playlist = append(list.Playlist[:from], list.Playlist[from+1:]...)
	list.Playlist = append(list.Playlist[:to], append([][]string{row}, list.Playlist[to:]...)...)
	return nil
}

// JumpTo sets the current position to the absolute index.
func (list *List) JumpTo(index int) error {
	list.mu.Lock()
	defer list.mu.Unlock()
	if index < 0 || index >= len(list.Playlist) {
		return ErrInvalidIndex
	}
	list.Position = index
	return nil
}

// ClearUpcoming removes every item after the current one.
func (list *List) ClearUpcoming() {
	list.mu.Lock()
	defer list.mu.Unlock()
	if len(list.Playlist) > list.Position+1 {
		list.Playlist = list.Playlist[:list.Position+1]
	}
}

// ClearAll empties the playlist.
func (list *List) ClearAll() {
	list.mu.Lock()
	defer list.mu.Unlock()
	list.Playlist = make([][]string, 0)
	list.Position = 0
}

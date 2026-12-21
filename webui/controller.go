package webui

import (
	"context"
	"time"

	"github.com/iotku/mumzic/playlist"
	"github.com/iotku/mumzic/radio"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
)

// Mode names, mirrored from the playback package (which can't be imported here without pulling in cgo/opus).
const (
	ModeQueue         = "queue"
	ModeInternetRadio = "internet_radio"
)

// Controller is the subset of *playback.Player used by the web UI.
type Controller interface {
	GetMode() string
	SetMode(mode string) error
	IsPlaying() bool
	IsLocalRadio() bool
	SetLocalRadio(enabled bool) error
	GetVolume() float32
	SetVolume(v float32)
	Elapsed() time.Duration
	GetActiveStation() *radio.Station
	GetStationTrack() string
	QueueSnapshot(max int) (items []playlist.Item, position int, total int)

	Resume() error
	Stop(shouldStop bool)
	SkipNext() error
	PlayAt(index int) error
	PlayStation(station radio.Station) error

	QueueEntries(entries []playlist.Entry, where string) error
	RemoveQueueItem(index int) error
	MoveQueueItem(from, to int) error
	ClearQueue(all bool)

	SetOnChange(fn func())
}

// Library provides access to local media.
type Library interface {
	Available() bool
	ListAlbums(query string) ([]search.Album, error)
	AlbumTracks(key string) ([]search.Track, error)
	SearchTracks(query string, limit int) ([]search.Track, error)
	Track(id int) (search.Track, bool)
}

// Resolver resolves a URL or search query into playable yt-dlp entries.
type Resolver func(ctx context.Context, input string, searchResults int) ([]youtubedl.PlaylistEntry, error)

// mediaLibrary is the default Library backed by media.db.
type mediaLibrary struct{}

func (mediaLibrary) Available() bool                                 { return search.LibraryAvailable() }
func (mediaLibrary) ListAlbums(q string) ([]search.Album, error)      { return search.ListAlbums(q) }
func (mediaLibrary) AlbumTracks(key string) ([]search.Track, error)   { return search.GetAlbumTracks(key) }
func (mediaLibrary) Track(id int) (search.Track, bool)                { return search.GetTrack(id) }
func (mediaLibrary) SearchTracks(q string, n int) ([]search.Track, error) {
	return search.SearchTracks(q, n)
}

package search

import (
	"database/sql"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iotku/mumzic/database"
)

// Track is a single track from the media database.
type Track struct {
	ID     int    `json:"id"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Title  string `json:"title"`
	Path   string `json:"-"`
	Human  string `json:"human"`
}

// Album is a group of tracks, either by album tag or (for untagged files) by parent folder.
type Album struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Artist     string `json:"artist"`
	TrackCount int    `json:"track_count"`
	IsFolder   bool   `json:"is_folder"`
}

const variousArtists = "Various Artists"

// FormatTrackHuman builds a human friendly title, falling back to the file name for untagged files.
func FormatTrackHuman(artist, title, path string) string {
	artist, title = strings.TrimSpace(artist), strings.TrimSpace(title)
	switch {
	case artist != "" && title != "":
		return artist + " - " + title
	case title != "":
		return title
	default:
		base := filepath.Base(path)
		return strings.TrimSuffix(base, filepath.Ext(base))
	}
}

// AlbumKey returns the grouping key for a track.
func AlbumKey(album, path string) string {
	if a := strings.TrimSpace(album); a != "" {
		return "album:" + a
	}
	return "folder:" + filepath.Dir(path)
}

// LibraryAvailable reports whether a media database is loaded.
func LibraryAvailable() bool {
	return database.MediaDB != nil
}

func allTracks(db *sql.DB) ([]Track, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.Query("SELECT ROWID, artist, album, title, path FROM music")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tracks []Track
	for rows.Next() {
		var t Track
		if err := rows.Scan(&t.ID, &t.Artist, &t.Album, &t.Title, &t.Path); err != nil {
			return nil, err
		}
		t.Human = FormatTrackHuman(t.Artist, t.Title, t.Path)
		tracks = append(tracks, t)
	}
	return tracks, rows.Err()
}

// ListAlbums groups the media database into albums, optionally filtered by a case-insensitive query.
func ListAlbums(query string) ([]Album, error) {
	return listAlbums(database.MediaDB, query)
}

func listAlbums(db *sql.DB, query string) ([]Album, error) {
	tracks, err := allTracks(db)
	if err != nil {
		return nil, err
	}

	byKey := make(map[string]*Album)
	artists := make(map[string]string) // lowercased artists of every track, for filtering
	var order []string
	for _, t := range tracks {
		key := AlbumKey(t.Album, t.Path)
		artists[key] += "\n" + strings.ToLower(t.Artist)
		a, ok := byKey[key]
		if !ok {
			a = &Album{Key: key, Artist: strings.TrimSpace(t.Artist)}
			if strings.HasPrefix(key, "folder:") {
				a.IsFolder = true
				a.Name = filepath.Base(filepath.Dir(t.Path))
			} else {
				a.Name = strings.TrimSpace(t.Album)
			}
			byKey[key] = a
			order = append(order, key)
		} else if a.Artist != strings.TrimSpace(t.Artist) && strings.TrimSpace(t.Artist) != "" {
			if a.Artist == "" {
				a.Artist = strings.TrimSpace(t.Artist)
			} else {
				a.Artist = variousArtists
			}
		}
		a.TrackCount++
	}

	q := strings.ToLower(strings.TrimSpace(query))
	albums := make([]Album, 0, len(order))
	for _, k := range order {
		a := byKey[k]
		if q != "" && !strings.Contains(strings.ToLower(a.Name), q) && !strings.Contains(artists[k], q) {
			continue
		}
		albums = append(albums, *a)
	}
	sort.SliceStable(albums, func(i, j int) bool {
		return strings.ToLower(albums[i].Name) < strings.ToLower(albums[j].Name)
	})
	return albums, nil
}

// GetAlbumTracks returns all tracks belonging to albumKey, sorted by path.
func GetAlbumTracks(albumKey string) ([]Track, error) {
	return getAlbumTracks(database.MediaDB, albumKey)
}

func getAlbumTracks(db *sql.DB, albumKey string) ([]Track, error) {
	tracks, err := allTracks(db)
	if err != nil {
		return nil, err
	}
	var out []Track
	for _, t := range tracks {
		if AlbumKey(t.Album, t.Path) == albumKey {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// SearchTracks finds tracks whose artist, title, album or path contain query.
func SearchTracks(query string, limit int) ([]Track, error) {
	return searchTracks(database.MediaDB, query, limit)
}

func searchTracks(db *sql.DB, query string, limit int) ([]Track, error) {
	if db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	like := "%" + strings.TrimSpace(query) + "%"
	rows, err := db.Query(`SELECT ROWID, artist, album, title, path FROM music
		WHERE artist LIKE ? OR title LIKE ? OR album LIKE ? OR path LIKE ?
		ORDER BY artist, album, path LIMIT ?`, like, like, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Track
	for rows.Next() {
		var t Track
		if err := rows.Scan(&t.ID, &t.Artist, &t.Album, &t.Title, &t.Path); err != nil {
			return nil, err
		}
		t.Human = FormatTrackHuman(t.Artist, t.Title, t.Path)
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTrack returns a single track by ID.
func GetTrack(id int) (Track, bool) {
	db := database.MediaDB
	if db == nil {
		return Track{}, false
	}
	var t Track
	err := db.QueryRow("SELECT ROWID, artist, album, title, path FROM music WHERE ROWID = ?", id).
		Scan(&t.ID, &t.Artist, &t.Album, &t.Title, &t.Path)
	if err != nil {
		return Track{}, false
	}
	t.Human = FormatTrackHuman(t.Artist, t.Title, t.Path)
	return t, true
}

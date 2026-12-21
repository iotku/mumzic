// Package radio manages the preset list of internet radio stations.
package radio

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Station is a preset internet radio station.
type Station struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Genre    string `json:"genre,omitempty"`
	UseYtDLP bool   `json:"use_ytdlp,omitempty"` // stream through yt-dlp instead of handing the URL to ffmpeg directly
}

// DefaultStations is the starter list written when no stations file exists.
var DefaultStations = []Station{
	{ID: "somafm-groove-salad", Name: "SomaFM: Groove Salad", URL: "https://ice1.somafm.com/groovesalad-128-mp3", Genre: "Ambient / Downtempo"},
	{ID: "somafm-drone-zone", Name: "SomaFM: Drone Zone", URL: "https://ice1.somafm.com/dronezone-128-mp3", Genre: "Ambient / Space"},
	{ID: "somafm-defcon", Name: "SomaFM: DEF CON Radio", URL: "https://ice1.somafm.com/defcon-128-mp3", Genre: "Electronic"},
	{ID: "somafm-space-station", Name: "SomaFM: Space Station Soma", URL: "https://ice1.somafm.com/spacestation-128-mp3", Genre: "Space / Electronica"},
	{ID: "nightride-fm", Name: "Nightride FM", URL: "https://stream.nightride.fm/nightride.m4a", Genre: "Synthwave"},
	{ID: "radio-paradise-main", Name: "Radio Paradise: Main Mix", URL: "https://stream.radioparadise.com/aac-320", Genre: "Eclectic"},
}

// Store is a thread-safe, file backed list of stations.
type Store struct {
	mu       sync.RWMutex
	path     string
	stations []Station
}

// LoadOrCreate loads stations from path, creating it with DefaultStations if it does not exist.
func LoadOrCreate(path string) (*Store, error) {
	s := &Store{path: path}
	data, err := os.ReadFile(path) // #nosec G304 -- path comes from a CLI flag
	if errors.Is(err, os.ErrNotExist) {
		s.stations = append([]Station(nil), DefaultStations...)
		return s, s.save()
	} else if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.stations); err != nil {
		return nil, errors.New("invalid stations file " + path + ": " + err.Error())
	}
	return s, nil
}

// List returns a copy of all stations.
func (s *Store) List() []Station {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Station(nil), s.stations...)
}

// Get returns a station by ID.
func (s *Store) Get(id string) (Station, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, st := range s.stations {
		if st.ID == id {
			return st, true
		}
	}
	return Station{}, false
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(name string) string {
	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if slug == "" {
		slug = "station"
	}
	return slug
}

// ValidateURL checks that a stream URL is an absolute http(s) URL.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("stream URL must be an absolute http:// or https:// URL")
	}
	return nil
}

// Add validates and adds a station, generating a unique ID. The saved station is returned.
func (s *Store) Add(st Station) (Station, error) {
	st.Name = strings.TrimSpace(st.Name)
	st.URL = strings.TrimSpace(st.URL)
	st.Genre = strings.TrimSpace(st.Genre)
	if st.Name == "" {
		return Station{}, errors.New("station name is required")
	}
	if err := ValidateURL(st.URL); err != nil {
		return Station{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	base := slugify(st.Name)
	st.ID = base
	for i := 2; s.hasID(st.ID); i++ {
		st.ID = base + "-" + strconv.Itoa(i)
	}
	s.stations = append(s.stations, st)
	if err := s.save(); err != nil {
		s.stations = s.stations[:len(s.stations)-1]
		return Station{}, err
	}
	return st, nil
}

// Remove deletes a station by ID.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, st := range s.stations {
		if st.ID == id {
			old := s.stations
			s.stations = append(append([]Station(nil), s.stations[:i]...), s.stations[i+1:]...)
			if err := s.save(); err != nil {
				s.stations = old
				return err
			}
			return nil
		}
	}
	return errors.New("station not found")
}

func (s *Store) hasID(id string) bool {
	for _, st := range s.stations {
		if st.ID == id {
			return true
		}
	}
	return false
}

// save atomically writes the stations to disk. Caller must hold the write lock (or own s exclusively).
func (s *Store) save() error {
	data, err := json.MarshalIndent(s.stations, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".radios-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

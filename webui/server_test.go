package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iotku/mumzic/playlist"
	"github.com/iotku/mumzic/radio"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
)

type fakeCtrl struct {
	mu         sync.RWMutex
	mode       string
	playing    bool
	localRadio bool
	volume     float32
	station      *radio.Station
	stationTrack string
	list         playlist.List
	onChange   func()
}

func newFakeCtrl() *fakeCtrl {
	return &fakeCtrl{mode: ModeQueue, volume: 0.3}
}

func (f *fakeCtrl) GetMode() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.mode
}
func (f *fakeCtrl) IsPlaying() bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.playing
}
func (f *fakeCtrl) IsLocalRadio() bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.localRadio
}
func (f *fakeCtrl) GetVolume() float32 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.volume
}
func (f *fakeCtrl) Elapsed() time.Duration { return 0 }
func (f *fakeCtrl) SetOnChange(fn func()) {
	f.mu.Lock()
	f.onChange = fn
	f.mu.Unlock()
}
func (f *fakeCtrl) GetActiveStation() *radio.Station {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.station == nil {
		return nil
	}
	st := *f.station
	return &st
}
func (f *fakeCtrl) GetStationTrack() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.stationTrack
}
func (f *fakeCtrl) SetVolume(v float32) {
	f.mu.Lock()
	f.volume = v
	f.mu.Unlock()
	f.notify()
}
func (f *fakeCtrl) Stop(bool) {
	f.mu.Lock()
	f.playing = false
	f.mu.Unlock()
	f.notify()
}
func (f *fakeCtrl) SetLocalRadio(en bool) error {
	f.mu.Lock()
	f.localRadio = en
	f.mu.Unlock()
	f.notify()
	return nil
}
func (f *fakeCtrl) QueueSnapshot(m int) ([]playlist.Item, int, int) {
	return f.list.Snapshot(m)
}
func (f *fakeCtrl) SetMode(m string) error {
	f.mu.Lock()
	f.mode = m
	f.playing = false
	if m == ModeQueue {
		f.station = nil
	}
	f.mu.Unlock()
	f.notify()
	return nil
}
func (f *fakeCtrl) Resume() error {
	f.mu.Lock()
	f.playing = true
	f.mu.Unlock()
	f.notify()
	return nil
}
func (f *fakeCtrl) SkipNext() error {
	f.mu.RLock()
	m := f.mode
	f.mu.RUnlock()
	if m == ModeInternetRadio {
		return errors.New("not in queue mode")
	}
	f.list.Next()
	f.notify()
	return nil
}
func (f *fakeCtrl) PlayAt(i int) error {
	if err := f.list.JumpTo(i); err != nil {
		return err
	}
	f.mu.Lock()
	f.mode = ModeQueue
	f.playing = true
	f.mu.Unlock()
	f.notify()
	return nil
}
func (f *fakeCtrl) PlayStation(st radio.Station) error {
	f.mu.Lock()
	f.mode = ModeInternetRadio
	f.station = &st
	f.playing = true
	f.mu.Unlock()
	f.notify()
	return nil
}
func (f *fakeCtrl) QueueEntries(entries []playlist.Entry, where string) error {
	if where == "next" || where == "now" {
		f.list.QueueEntriesNext(entries)
		if where == "now" {
			f.mu.Lock()
			f.mode = ModeQueue
			f.playing = true
			f.mu.Unlock()
		}
	} else {
		f.list.QueueEntries(entries)
	}
	f.notify()
	return nil
}
func (f *fakeCtrl) RemoveQueueItem(i int) error { err := f.list.RemoveAt(i); f.notify(); return err }
func (f *fakeCtrl) MoveQueueItem(a, b int) error {
	err := f.list.Move(a, b)
	f.notify()
	return err
}
func (f *fakeCtrl) ClearQueue(all bool) {
	if all {
		f.list.ClearAll()
	} else {
		f.list.ClearUpcoming()
	}
	f.notify()
}
func (f *fakeCtrl) notify() {
	f.mu.RLock()
	fn := f.onChange
	f.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

type fakeLib struct {
	albums []search.Album
	tracks map[string][]search.Track
}

func (l fakeLib) Available() bool { return true }
func (l fakeLib) ListAlbums(q string) ([]search.Album, error) {
	return l.albums, nil
}
func (l fakeLib) AlbumTracks(key string) ([]search.Track, error) {
	return l.tracks[key], nil
}
func (l fakeLib) SearchTracks(q string, n int) ([]search.Track, error) {
	return l.tracks["album:Spirit Phone"], nil
}
func (l fakeLib) Track(id int) (search.Track, bool) {
	for _, ts := range l.tracks {
		for _, t := range ts {
			if t.ID == id {
				return t, true
			}
		}
	}
	return search.Track{}, false
}

func newTestServer(t *testing.T) (*Server, *fakeCtrl, *radio.Store) {
	t.Helper()
	ctrl := newFakeCtrl()
	store, err := radio.LoadOrCreate(filepath.Join(t.TempDir(), "radios.json"))
	if err != nil {
		t.Fatal(err)
	}
	lib := fakeLib{
		albums: []search.Album{{Key: "album:Spirit Phone", Name: "Spirit Phone", Artist: "Lemon Demon", TrackCount: 2}},
		tracks: map[string][]search.Track{
			"album:Spirit Phone": {
				{ID: 1, Artist: "Lemon Demon", Album: "Spirit Phone", Title: "Lifetime", Path: "/m/01.flac", Human: "Lemon Demon - Lifetime"},
				{ID: 2, Artist: "Lemon Demon", Album: "Spirit Phone", Title: "Reaganomics", Path: "/m/12.flac", Human: "Lemon Demon - Reaganomics"},
			},
		},
	}
	srv := New(ctrl, store,
		WithLibrary(lib),
		WithURLAllower(func(u string) bool { return strings.HasPrefix(u, "https://www.youtube.com/") }),
		WithResolver(func(_ context.Context, input string, _ int) ([]youtubedl.PlaylistEntry, error) {
			return []youtubedl.PlaylistEntry{
				{URL: "https://www.youtube.com/watch?v=1", Title: "YT 1"},
				{URL: "https://evil.example/bad", Title: "Bad"},
				{URL: "https://www.youtube.com/watch?v=2", Title: "YT 2"},
			}, nil
		}),
	)
	t.Cleanup(srv.Close)
	return srv, ctrl, store
}

func doReq(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Host = "127.0.0.1:8080"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStaticAndSecurityHeaders(t *testing.T) {
	srv, _, _ := newTestServer(t)
	rec := doReq(t, srv, http.MethodGet, "/", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "mumzic") {
		t.Fatalf("unexpected root response: %d", rec.Code)
	}

	// Host header DNS rebinding protection
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Host = "evil.example:8080"
	rebRec := httptest.NewRecorder()
	srv.ServeHTTP(rebRec, req)
	if rebRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback host, got %d", rebRec.Code)
	}

	// Content-Type CSRF protection
	req = httptest.NewRequest(http.MethodPost, "/api/player/stop", strings.NewReader("{}"))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "text/plain")
	csrfRec := httptest.NewRecorder()
	srv.ServeHTTP(csrfRec, req)
	if csrfRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain, got %d", csrfRec.Code)
	}
}

func TestQueueAlbumAndDLPPlaylist(t *testing.T) {
	srv, ctrl, _ := newTestServer(t)

	rec := doReq(t, srv, http.MethodPost, "/api/library/queue", map[string]any{"album_key": "album:Spirit Phone"})
	if rec.Code != http.StatusOK {
		t.Fatalf("queue album failed: %d %s", rec.Code, rec.Body.String())
	}
	if ctrl.list.Size() != 2 {
		t.Fatalf("expected 2 tracks in queue, got %d", ctrl.list.Size())
	}

	rec = doReq(t, srv, http.MethodPost, "/api/dlp/queue", map[string]any{"input": "https://www.youtube.com/playlist?list=x"})
	if rec.Code != http.StatusOK {
		t.Fatalf("dlp queue failed: %d %s", rec.Code, rec.Body.String())
	}
	if ctrl.list.Size() != 4 {
		t.Fatalf("expected 4 tracks (1 non-whitelisted skipped), got %d", ctrl.list.Size())
	}

	// Reorder & remove
	rec = doReq(t, srv, http.MethodPost, "/api/queue/move", map[string]any{"from": 3, "to": 1})
	if rec.Code != http.StatusOK {
		t.Fatalf("move failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodPost, "/api/queue/remove", map[string]any{"index": 2})
	if rec.Code != http.StatusOK || ctrl.list.Size() != 3 {
		t.Fatalf("remove failed: %d size=%d", rec.Code, ctrl.list.Size())
	}
}

func TestInternetRadioModePreservesQueue(t *testing.T) {
	srv, ctrl, _ := newTestServer(t)

	doReq(t, srv, http.MethodPost, "/api/library/queue", map[string]any{"album_key": "album:Spirit Phone"})
	rec := doReq(t, srv, http.MethodPost, "/api/radio/stations", map[string]any{
		"name":  "Test Stream",
		"url":   "https://example.com/live.mp3",
		"genre": "Test",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("add station failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(t, srv, http.MethodPost, "/api/radio/play", map[string]any{"id": "test-stream"})
	if rec.Code != http.StatusOK {
		t.Fatalf("play station failed: %d %s", rec.Code, rec.Body.String())
	}
	if ctrl.GetMode() != ModeInternetRadio || !ctrl.IsPlaying() || ctrl.list.Size() != 2 {
		t.Fatalf("radio mode did not preserve queue: mode=%s playing=%v size=%d", ctrl.GetMode(), ctrl.IsPlaying(), ctrl.list.Size())
	}

	ctrl.mu.Lock()
	ctrl.stationTrack = "Artist - Live Track"
	ctrl.mu.Unlock()
	stateRec := doReq(t, srv, http.MethodGet, "/api/state", nil)
	if !strings.Contains(stateRec.Body.String(), `"station_track":"Artist - Live Track"`) {
		t.Fatalf("expected station_track in state, got %s", stateRec.Body.String())
	}

	// Switch back to queue mode
	rec = doReq(t, srv, http.MethodPost, "/api/mode", map[string]any{"mode": ModeQueue})
	if rec.Code != http.StatusOK || ctrl.GetMode() != ModeQueue || ctrl.list.Size() != 2 {
		t.Fatalf("switch back failed: %d mode=%s size=%d", rec.Code, ctrl.GetMode(), ctrl.list.Size())
	}

	// Delete station
	rec = doReq(t, srv, http.MethodPost, "/api/radio/stations/delete", map[string]any{"id": "test-stream"})
	if rec.Code != http.StatusOK {
		t.Fatalf("delete station failed: %d %s", rec.Code, rec.Body.String())
	}
}

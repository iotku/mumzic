// Package webui serves a local web interface for managing the mumzic queue and internet radio.
package webui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iotku/mumzic/playlist"
	"github.com/iotku/mumzic/radio"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
)

//go:embed static
var staticFiles embed.FS

// MaxQueueItems limits how many queue items are sent to the browser in a single state update.
const MaxQueueItems = 500

// State is the snapshot of the player pushed to browsers.
type State struct {
	Mode             string          `json:"mode"`
	Playing          bool            `json:"playing"`
	LocalRadio       bool            `json:"local_radio"`
	Volume           int             `json:"volume"`
	Elapsed          float64         `json:"elapsed"`
	Position         int             `json:"position"`
	QueueTotal       int             `json:"queue_total"`
	Queue            []playlist.Item `json:"queue"`
	Station          *radio.Station  `json:"station"`
	StationTrack     string          `json:"station_track,omitempty"`
	Stations         []radio.Station `json:"stations"`
	LibraryAvailable bool            `json:"library_available"`
}

// Server is the web UI HTTP handler.
type Server struct {
	ctrl     Controller
	stations *radio.Store
	library  Library
	resolve  Resolver
	allowURL func(string) bool
	cover    func(string) ([]byte, error)

	// allowAnyHost disables the loopback Host header check (used when deliberately bound to a non-loopback address)
	allowAnyHost bool

	mux     *http.ServeMux
	hub     *hub
	covers  coverCache
	trigger chan struct{}
	done    chan struct{}
	once    sync.Once
}

// Option customises a Server (mainly for tests).
type Option func(*Server)

func WithLibrary(l Library) Option                     { return func(s *Server) { s.library = l } }
func WithResolver(r Resolver) Option                   { return func(s *Server) { s.resolve = r } }
func WithURLAllower(f func(string) bool) Option        { return func(s *Server) { s.allowURL = f } }
func WithCoverLoader(f func(string) ([]byte, error)) Option { return func(s *Server) { s.cover = f } }
func WithAllowAnyHost(allow bool) Option               { return func(s *Server) { s.allowAnyHost = allow } }

// New creates a Server and registers itself as the controller's change listener.
func New(ctrl Controller, stations *radio.Store, opts ...Option) *Server {
	s := &Server{
		ctrl:     ctrl,
		stations: stations,
		library:  mediaLibrary{},
		resolve:  youtubedl.ResolveYtDL,
		allowURL: youtubedl.IsWhiteListedURL,
		cover:    loadCover,
		hub:      newHub(),
		trigger:  make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	for _, o := range opts {
		o(s)
	}
	s.routes()
	ctrl.SetOnChange(s.Notify)
	go s.broadcastLoop()
	return s
}

// IsLoopbackAddr reports whether a listen address only binds to loopback.
func IsLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	return isLoopbackHost(host)
}

func isLoopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Notify schedules a state broadcast to all connected browsers. It never blocks.
func (s *Server) Notify() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// Close stops the broadcast loop and disconnects event streams.
func (s *Server) Close() {
	s.once.Do(func() { close(s.done) })
}

func (s *Server) broadcastLoop() {
	for {
		select {
		case <-s.done:
			return
		case <-s.trigger:
		}
		time.Sleep(50 * time.Millisecond) // coalesce bursts of changes
		select {
		case <-s.trigger:
		default:
		}
		data, err := json.Marshal(s.State())
		if err != nil {
			log.Println("webui: failed to marshal state:", err)
			continue
		}
		s.hub.broadcast(data)
	}
}

// State builds the current state snapshot.
func (s *Server) State() State {
	items, pos, total := s.ctrl.QueueSnapshot(MaxQueueItems)
	if items == nil {
		items = []playlist.Item{}
	}
	return State{
		Mode:             s.ctrl.GetMode(),
		Playing:          s.ctrl.IsPlaying(),
		LocalRadio:       s.ctrl.IsLocalRadio(),
		Volume:           int(math.Round(float64(s.ctrl.GetVolume() * 100))),
		Elapsed:          s.ctrl.Elapsed().Seconds(),
		Position:         pos,
		QueueTotal:       total,
		Queue:            items,
		Station:          s.ctrl.GetActiveStation(),
		StationTrack:     s.ctrl.GetStationTrack(),
		Stations:         s.stations.List(),
		LibraryAvailable: s.library.Available(),
	}
}

// ServeHTTP implements http.Handler with host / origin checks and security headers.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.allowAnyHost {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if !isLoopbackHost(host) { // protects against DNS rebinding
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; frame-ancestors 'none'")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Cross-site requests can't send application/json without a CORS preflight, which we never answer.
		ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if ct != "application/json" {
			writeErr(w, http.StatusUnsupportedMediaType, errors.New("content type must be application/json"))
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
			writeErr(w, http.StatusForbidden, errors.New("cross-origin request rejected"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux = http.NewServeMux()
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	s.mux.Handle("/", http.FileServer(http.FS(static)))

	s.mux.HandleFunc("/api/state", s.get(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.State())
	}))
	s.mux.HandleFunc("/api/events", s.get(s.handleEvents))
	s.mux.HandleFunc("/api/cover/current", s.get(s.handleCover))

	// player
	s.mux.HandleFunc("/api/mode", s.post(s.handleMode))
	s.mux.HandleFunc("/api/player/play", s.post(func(w http.ResponseWriter, r *http.Request) {
		s.respond(w, s.ctrl.Resume())
	}))
	s.mux.HandleFunc("/api/player/stop", s.post(func(w http.ResponseWriter, r *http.Request) {
		s.ctrl.Stop(true)
		s.respond(w, nil)
	}))
	s.mux.HandleFunc("/api/player/skip", s.post(func(w http.ResponseWriter, r *http.Request) {
		s.respond(w, s.ctrl.SkipNext())
	}))
	s.mux.HandleFunc("/api/player/volume", s.post(s.handleVolume))
	s.mux.HandleFunc("/api/player/local-radio", s.post(s.handleLocalRadio))

	// queue
	s.mux.HandleFunc("/api/queue/play", s.post(s.handleQueuePlay))
	s.mux.HandleFunc("/api/queue/remove", s.post(s.handleQueueRemove))
	s.mux.HandleFunc("/api/queue/move", s.post(s.handleQueueMove))
	s.mux.HandleFunc("/api/queue/clear", s.post(s.handleQueueClear))

	// local library
	s.mux.HandleFunc("/api/library/albums", s.get(s.handleAlbums))
	s.mux.HandleFunc("/api/library/album", s.get(s.handleAlbumTracks))
	s.mux.HandleFunc("/api/library/tracks", s.get(s.handleTracks))
	s.mux.HandleFunc("/api/library/queue", s.post(s.handleLibraryQueue))

	// yt-dlp
	s.mux.HandleFunc("/api/dlp/resolve", s.post(s.handleDLPResolve))
	s.mux.HandleFunc("/api/dlp/queue", s.post(s.handleDLPQueue))

	// internet radio
	s.mux.HandleFunc("/api/radio/stations", s.handleStations)
	s.mux.HandleFunc("/api/radio/stations/delete", s.post(s.handleStationDelete))
	s.mux.HandleFunc("/api/radio/play", s.post(s.handleRadioPlay))
}

// --- helpers ---

func (s *Server) get(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
			return
		}
		h(w, r)
	}
}

func (s *Server) post(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
			return
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
}

func (s *Server) respond(w http.ResponseWriter, err error) {
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return errors.New("invalid request body: " + err.Error())
	}
	return nil
}

func queuePosition(p string) (string, error) {
	switch p {
	case "", "end":
		return "end", nil
	case "next", "now":
		return p, nil
	}
	return "", errors.New("position must be end, next or now")
}

// --- handlers ---

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")

	ch := s.hub.subscribe()
	defer s.hub.unsubscribe(ch)

	initial, _ := json.Marshal(s.State())
	writeEvent(w, initial)
	flusher.Flush()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		case data := <-ch:
			writeEvent(w, data)
			flusher.Flush()
		case <-ping.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
		}
	}
}

func writeEvent(w http.ResponseWriter, data []byte) {
	_, _ = w.Write([]byte("event: state\ndata: "))
	_, _ = w.Write(data)
	_, _ = w.Write([]byte("\n\n"))
}

func (s *Server) handleCover(w http.ResponseWriter, r *http.Request) {
	if s.ctrl.GetMode() != ModeQueue {
		http.NotFound(w, r)
		return
	}
	items, _, _ := s.ctrl.QueueSnapshot(1)
	if len(items) == 0 {
		http.NotFound(w, r)
		return
	}
	data, err := s.covers.get(items[0].Path, s.cover)
	if err != nil || len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}

func (s *Server) handleMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Mode != ModeQueue && req.Mode != ModeInternetRadio {
		writeErr(w, http.StatusBadRequest, errors.New("mode must be queue or internet_radio"))
		return
	}
	s.respond(w, s.ctrl.SetMode(req.Mode))
}

func (s *Server) handleVolume(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Volume int `json:"volume"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Volume < 1 || req.Volume > 100 {
		writeErr(w, http.StatusBadRequest, errors.New("volume must be between 1 and 100"))
		return
	}
	s.ctrl.SetVolume(float32(req.Volume) / 100)
	s.respond(w, nil)
}

func (s *Server) handleLocalRadio(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.respond(w, s.ctrl.SetLocalRadio(req.Enabled))
}

type indexReq struct {
	Index int `json:"index"`
}

func (s *Server) handleQueuePlay(w http.ResponseWriter, r *http.Request) {
	var req indexReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.respond(w, s.ctrl.PlayAt(req.Index))
}

func (s *Server) handleQueueRemove(w http.ResponseWriter, r *http.Request) {
	var req indexReq
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.respond(w, s.ctrl.RemoveQueueItem(req.Index))
}

func (s *Server) handleQueueMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From int `json:"from"`
		To   int `json:"to"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.respond(w, s.ctrl.MoveQueueItem(req.From, req.To))
}

func (s *Server) handleQueueClear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		All bool `json:"all"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.ctrl.ClearQueue(req.All)
	s.respond(w, nil)
}

func (s *Server) handleAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.library.ListAlbums(r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if albums == nil {
		albums = []search.Album{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": s.library.Available(), "albums": albums})
}

func (s *Server) handleAlbumTracks(w http.ResponseWriter, r *http.Request) {
	tracks, err := s.library.AlbumTracks(r.URL.Query().Get("key"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if tracks == nil {
		tracks = []search.Track{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": tracks})
}

func (s *Server) handleTracks(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	tracks, err := s.library.SearchTracks(r.URL.Query().Get("q"), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if tracks == nil {
		tracks = []search.Track{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": s.library.Available(), "tracks": tracks})
}

func (s *Server) handleLibraryQueue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AlbumKey string `json:"album_key"`
		TrackIDs []int  `json:"track_ids"`
		Position string `json:"position"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pos, err := queuePosition(req.Position)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	var tracks []search.Track
	if req.AlbumKey != "" {
		if tracks, err = s.library.AlbumTracks(req.AlbumKey); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	for _, id := range req.TrackIDs {
		if t, ok := s.library.Track(id); ok {
			tracks = append(tracks, t)
		}
	}
	if len(tracks) == 0 {
		writeErr(w, http.StatusNotFound, errors.New("no matching tracks found"))
		return
	}

	entries := make([]playlist.Entry, 0, len(tracks))
	for _, t := range tracks {
		entries = append(entries, playlist.Entry{Path: t.Path, Title: t.Human})
	}
	if err := s.ctrl.QueueEntries(entries, pos); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": len(entries)})
}

func (s *Server) resolveCtx(r *http.Request) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	go func() {
		select {
		case <-s.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

func (s *Server) handleDLPResolve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input string `json:"input"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := s.resolveCtx(r)
	defer cancel()
	entries, err := s.resolve(ctx, req.Input, 10)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleDLPQueue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input    string                    `json:"input"`
		Entries  []youtubedl.PlaylistEntry `json:"entries"`
		Position string                    `json:"position"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pos, err := queuePosition(req.Position)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	if len(req.Entries) == 0 {
		ctx, cancel := s.resolveCtx(r)
		defer cancel()
		if req.Entries, err = s.resolve(ctx, req.Input, 1); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}

	entries := make([]playlist.Entry, 0, len(req.Entries))
	skipped := 0
	for _, e := range req.Entries {
		if !strings.HasPrefix(e.URL, "http://") && !strings.HasPrefix(e.URL, "https://") || !s.allowURL(e.URL) {
			skipped++
			continue
		}
		entries = append(entries, playlist.Entry{Path: e.URL, Title: e.Title})
	}
	if len(entries) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("no whitelisted entries to queue"))
		return
	}
	if err := s.ctrl.QueueEntries(entries, pos); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": len(entries), "skipped": skipped})
}

func (s *Server) handleStations(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		writeJSON(w, http.StatusOK, map[string]any{"stations": s.stations.List()})
	case http.MethodPost:
		var st radio.Station
		if err := decode(r, &st); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if st.UseYtDLP && !s.allowURL(strings.TrimSpace(st.URL)) {
			writeErr(w, http.StatusBadRequest, errors.New("yt-dlp stations must match the URL whitelist"))
			return
		}
		saved, err := s.stations.Add(st)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		s.Notify()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "station": saved})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handleStationDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.stations.Remove(req.ID); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	s.Notify()
	s.respond(w, nil)
}

func (s *Server) handleRadioPlay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	st, ok := s.stations.Get(req.ID)
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New("station not found"))
		return
	}
	s.respond(w, s.ctrl.PlayStation(st))
}

// --- SSE hub ---

type hub struct {
	mu      sync.Mutex
	clients map[chan []byte]struct{}
}

func newHub() *hub {
	return &hub{clients: make(map[chan []byte]struct{})}
}

func (h *hub) subscribe() chan []byte {
	ch := make(chan []byte, 1)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

func (h *hub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	delete(h.clients, ch)
	h.mu.Unlock()
}

// broadcast delivers data to every client, replacing any undelivered (stale) state.
func (h *hub) broadcast(data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.clients {
		select {
		case ch <- data:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- data:
			default:
			}
		}
	}
}

package playback

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/playlist"
)

type fakeStream struct {
	name    string
	once    sync.Once
	ended   chan struct{}
	elapsed time.Duration
}

func (s *fakeStream) Play() error { return nil }
func (s *fakeStream) Stop() error { s.once.Do(func() { close(s.ended) }); return nil }
func (s *fakeStream) Wait()       { <-s.ended }
func (s *fakeStream) Elapsed() time.Duration {
	return s.elapsed
}
func (s *fakeStream) SetVolume(float32) {}

// harness runs a player with fake streams. Tracks named missing* fail to start, broken* end without playing anything.
type harness struct {
	*Player
	t *testing.T

	mu        sync.Mutex
	streams   []*fakeStream
	said      []string
	randoms   []string
	announces chan struct{} // if set, artwork isn't available until it's closed
}

func newHarness(t *testing.T) *harness {
	h := &harness{Player: NewPlayer(nil, database.Config{}), t: t}
	h.Player.newStream = func(track playlist.Track) (stream, error) {
		if strings.HasPrefix(track.Path, "missing") {
			return nil, errors.New("file not found")
		}
		s := &fakeStream{name: track.Path, ended: make(chan struct{}), elapsed: time.Second}
		if strings.HasPrefix(track.Path, "broken") {
			s.elapsed = 0
			_ = s.Stop()
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.streams = append(h.streams, s)
		return s, nil
	}
	h.Player.random = func() (playlist.Track, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.randoms) == 0 {
			return playlist.Track{}, ErrNoLocalTracks
		}
		name := h.randoms[0]
		if len(h.randoms) > 1 {
			h.randoms = h.randoms[1:]
		}
		return playlist.Track{Path: name, Human: name}, nil
	}
	h.Player.nowPlaying = func(track playlist.Track, _ bool, _ int) string {
		h.mu.Lock()
		wait := h.announces
		h.mu.Unlock()
		if wait != nil {
			<-wait
		}
		return "now playing " + track.Path
	}
	h.Player.say = func(msg string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.said = append(h.said, msg)
	}
	h.Player.setComment = func(string) {}
	return h
}

func track(name string) playlist.Track { return playlist.Track{Path: name, Human: name} }

func (h *harness) add(names ...string) {
	for _, name := range names {
		h.Enqueue(track(name))
	}
}

func (h *harness) saidCount(text string) (count int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, msg := range h.said {
		if strings.Contains(msg, text) {
			count++
		}
	}
	return
}

func (h *harness) history() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var names []string
	for _, s := range h.streams {
		names = append(names, s.name)
	}
	return strings.Join(names, " ")
}

// end lets the most recently started stream play until its end
func (h *harness) end() {
	h.mu.Lock()
	s := h.streams[len(h.streams)-1]
	h.mu.Unlock()
	_ = s.Stop()
}

// expect waits for the given streams to have been started, of which at most the last may still be playing
func (h *harness) expect(history string, playing bool) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		h.Player.mu.Lock()
		isPlaying := h.Player.stream != nil
		h.Player.mu.Unlock()
		if got := h.history(); got == history && isPlaying == playing {
			break
		} else if time.Now().After(deadline) {
			h.t.Fatalf("got %q (playing: %v), want %q (playing: %v)", got, isPlaying, history, playing)
		}
		time.Sleep(time.Millisecond)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	for i, s := range h.streams {
		if playing && i == len(h.streams)-1 {
			break
		}
		select {
		case <-s.ended:
		default:
			h.t.Errorf("%s is still playing", s.name)
		}
	}
}

func TestPlaysInOrder(t *testing.T) {
	h := newHarness(t)
	h.add("a", "b")
	h.expect("a", true)
	h.end()
	h.expect("a b", true)
	h.end()
	h.expect("a b", false)
	if len(h.Remaining()) != 0 {
		t.Error("finished track remains")
	}
	h.add("c")
	h.expect("a b c", true)
}

func TestSkipDuringAnnouncement(t *testing.T) {
	h := newHarness(t)
	h.announces = make(chan struct{})
	h.add("a", "b", "c", "d")
	h.Skip(1)
	close(h.announces)
	h.expect("a b", true)
	time.Sleep(20 * time.Millisecond)
	if h.saidCount("now playing a") != 0 {
		t.Error("announced a track which is no longer playing")
	}

	h.end()
	h.expect("a b c", true)
	time.Sleep(20 * time.Millisecond)
	h.expect("a b c", true) // a second watcher would have moved on to d
}

func TestUnplayableTracksAreSkipped(t *testing.T) {
	h := newHarness(t)
	h.add("a", "missing", "broken", "b")
	h.end()
	h.expect("a broken b", true)
	if h.saidCount("Error") != 2 {
		t.Errorf("got %q", h.said)
	}
	h.Stop()

	h = newHarness(t)
	h.add("missing", "broken")
	h.expect("broken", false)
}

func TestConcurrentSkips(t *testing.T) {
	h := newHarness(t)
	var names []string
	for i := 0; i <= 20; i++ {
		names = append(names, fmt.Sprint(i))
	}
	h.add(names...)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.Skip(1)
		}()
	}
	wg.Wait()
	h.expect(strings.Join(names, " "), true)
}

func TestStopDuringAdvance(t *testing.T) {
	for i := 0; i < 200; i++ {
		h := newHarness(t)
		h.add("a", "b")
		go h.end()
		h.Stop()
		time.Sleep(100 * time.Microsecond)
		h.expect(h.history(), false)
	}
}

func TestSkipAmounts(t *testing.T) {
	h := newHarness(t)
	h.add("a", "b", "c", "d")
	if skipped, available := h.Skip(12); skipped != 1 || available != 3 {
		t.Errorf("got %d of %d", skipped, available)
	}
	h.expect("a b", true)
	h.Skip(2)
	h.expect("a b d", true)
	h.Skip(1)
	h.expect("a b d", false)
}

func TestStopAndResume(t *testing.T) {
	h := newHarness(t)
	h.Resume() // nothing to play
	h.add("a")
	h.Stop()
	h.expect("a", false)
	h.Resume()
	h.expect("a a", true)
	h.Stop()
	h.add("b") // continues with b rather than repeating a
	h.expect("a a b", true)
}

func TestPendingTracksAreKept(t *testing.T) {
	h := newHarness(t)
	h.EnqueueNext(track("a"))
	h.expect("", false)
	h.add("b")
	h.expect("a", true)
	h.end()
	h.expect("a b", true)

	h = newHarness(t)
	h.Enqueue(track("a"), track("b"), track("c"))
	h.expect("a", true)
}

func TestPlayNow(t *testing.T) {
	h := newHarness(t)
	h.add("a", "b")
	h.PlayNow(track("x"))
	h.expect("a x", true)
	h.end()
	h.expect("a x b", true)
}

func TestRadio(t *testing.T) {
	h := newHarness(t)
	if err := h.EnableRadio(); !errors.Is(err, ErrNoLocalTracks) {
		t.Errorf("got %v", err)
	}
	if h.DisableRadio() {
		t.Error("radio enabled without tracks")
	}

	h.randoms = []string{"r"}
	if err := h.EnableRadio(); err != nil {
		t.Fatal(err)
	}
	h.expect("r", true)
	h.EnqueueNext(track("x"))
	h.end()
	h.expect("r x", true) // queued tracks come before random ones
	h.end()
	h.expect("r x r", true)
	h.Skip(5)
	h.expect("r x r r", true)
	h.Stop()
	h.expect("r x r r", false)
	if h.DisableRadio() {
		t.Error("radio still enabled after stop")
	}
}

func TestRadioGivesUp(t *testing.T) {
	h := newHarness(t)
	h.randoms = []string{"missing"}
	if err := h.EnableRadio(); err != nil {
		t.Fatal(err)
	}
	h.expect("", false)
	if h.saidCount("Error") != maxRadioFailures || h.saidCount("Disabled Radio") != 1 {
		t.Errorf("got %q", h.said)
	}
}

package playback

import (
	"context"
	"errors"
	"html"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/messages"
	"github.com/iotku/mumzic/playlist"
	"github.com/iotku/mumzic/radio"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
	"layeh.com/gumble/gumble"
	"layeh.com/gumble/gumble/MumbleProto"
	"layeh.com/gumble/gumbleffmpeg"
	_ "layeh.com/gumble/opus"
)

// Playback modes
const (
	ModeQueue         = "queue"          // play from the queue (optionally shuffling local files with IsRadio)
	ModeInternetRadio = "internet_radio" // play a preset internet radio station, the queue is preserved
)

// Queue insert positions for QueueEntries
const (
	QueueEnd  = "end"
	QueueNext = "next"
	QueueNow  = "now"
)

type Player struct {
	stream   *gumbleffmpeg.Stream
	Client   *gumble.Client
	targets  []*gumble.User
	Playlist playlist.List
	Volume   float32
	IsRadio  bool // local shuffle "radio" (random tracks from media.db), only used in ModeQueue
	Config   *database.Config

	// Syncronization
	mu         sync.RWMutex
	stopCtx    context.Context
	stopCancel context.CancelFunc
	stopDone   chan struct{}
	isPlaying  bool

	mode          string
	activeStation *radio.Station
	stationTrack  string
	onChange      func()
}

func (player *Player) AddTarget(username string) {
	user := player.Client.Users.Find(username)
	if user == nil {
		return // user not found
	}
	for _, v := range player.targets {
		if v.UserID == user.UserID {
			player.RemoveTarget(v.Name)
			break
		}
	}
	player.targets = append(player.targets, user)
	player.TargetUsers()
}

func (player *Player) RemoveTarget(username string) {
	user := player.Client.Users.Find(username)
	if user == nil {
		return
	}
	for i, v := range player.targets {
		if v.UserID == user.UserID {
			player.targets = append(player.targets[:i], player.targets[i+1:]...)
			break
		}
	}
	player.TargetUsers()
}

func (player *Player) TargetUsers() {
	if len(player.targets) == 0 {
		player.Client.VoiceTarget = nil
		return
	}
	player.Client.VoiceTarget = &gumble.VoiceTarget{ID: uint32(2)}
	ownChannel := player.Client.Self.Channel
	player.Client.VoiceTarget.AddChannel(ownChannel, false, false, "radio")
	packet := MumbleProto.VoiceTarget{
		Id:      &player.Client.VoiceTarget.ID,
		Targets: make([]*MumbleProto.VoiceTarget_Target, 0, len(player.targets)+1),
	}
	for _, v := range player.targets {
		player.Client.VoiceTarget.AddUser(v)
		packet.Targets = append(packet.Targets, &MumbleProto.VoiceTarget_Target{
			Session: []uint32{v.Session},
		})
	}

	packet.Targets = append(packet.Targets, &MumbleProto.VoiceTarget_Target{
		ChannelId: &ownChannel.ID,
	})

	err := player.Client.Conn.WriteProto(&packet)
	if err != nil {
		log.Println(err)
	}
}

func NewPlayer(client *gumble.Client, config *database.Config) *Player {
	ctx, cancel := context.WithCancel(context.Background())
	return &Player{
		stream:  nil,
		Client:  client,
		targets: make([]*gumble.User, 0),
		Playlist: playlist.List{
			Playlist: make([][]string, 0),
			Position: 0,
		},
		Volume:     config.Volume,
		IsRadio:    false,
		Config:     config,
		stopCtx:    ctx,
		stopCancel: cancel,
		stopDone:   make(chan struct{}),
		isPlaying:  false,
		mode:       ModeQueue,
	}
}

// SetOnChange registers a callback which is invoked (without locks held) whenever the player state changes.
// The callback must not block.
func (player *Player) SetOnChange(fn func()) {
	player.mu.Lock()
	defer player.mu.Unlock()
	player.onChange = fn
}

// NotifyChange informs the registered listener (e.g. the web UI) that the player state may have changed.
func (player *Player) NotifyChange() {
	player.mu.RLock()
	fn := player.onChange
	player.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// GetMode returns the current playback mode (ModeQueue or ModeInternetRadio)
func (player *Player) GetMode() string {
	player.mu.RLock()
	defer player.mu.RUnlock()
	return player.mode
}

// GetActiveStation returns a copy of the selected internet radio station, or nil.
func (player *Player) GetActiveStation() *radio.Station {
	player.mu.RLock()
	defer player.mu.RUnlock()
	if player.activeStation == nil {
		return nil
	}
	st := *player.activeStation
	return &st
}

// GetStationTrack returns the live ICY track title announced by the active station, if any.
func (player *Player) GetStationTrack() string {
	player.mu.RLock()
	defer player.mu.RUnlock()
	return player.stationTrack
}

// SetMode switches between queue and internet radio mode. Whatever is currently playing is stopped,
// but the queue (and its position) is preserved.
func (player *Player) SetMode(mode string) error {
	if mode != ModeQueue && mode != ModeInternetRadio {
		return errors.New("unknown mode: " + mode)
	}
	if player.GetMode() == mode {
		return nil
	}
	player.Stop(true)
	player.mu.Lock()
	player.mode = mode
	player.activeStation = nil
	player.stationTrack = ""
	player.mu.Unlock()
	player.NotifyChange()
	return nil
}

// EnsureQueueMode switches back to queue mode if internet radio mode is active.
func (player *Player) EnsureQueueMode() {
	if player.GetMode() != ModeQueue {
		_ = player.SetMode(ModeQueue)
	}
}

// IsStopped returns true if the Stream exists and claims to be stopped
func (player *Player) IsStopped() bool {
	return player.stream == nil || player.stream.State() == gumbleffmpeg.StateStopped
}

// IsPlaying returns true if the Stream exists and claims to be playing
func (player *Player) IsPlaying() bool {
	player.mu.RLock()
	defer player.mu.RUnlock()
	return player.isPlaying && player.stream != nil && player.stream.State() == gumbleffmpeg.StatePlaying
}

// Elapsed returns how long the current stream has been playing.
func (player *Player) Elapsed() time.Duration {
	stream := player.stream
	if stream == nil || !player.IsPlaying() {
		return 0
	}
	return stream.Elapsed()
}

// PlayCurrent plays the playlist at the current position should the player not already be playing.
func (player *Player) PlayCurrent() {
	if !player.Playlist.IsEmpty() && !player.IsPlaying() {
		player.Play(player.Playlist.GetCurrentPath())
	}
}

// WaitForStop waits for the playback stream to end and performs the upcoming action
func (player *Player) WaitForStop() {
	if player.IsStopped() {
		return
	}

	// Wait for either stream completion or stop signal
	stream := player.stream
	done := make(chan struct{})
	go func() {
		defer close(done)
		stream.Wait()
	}()

	select {
	case <-done: // Stream finished
	case <-player.stopCtx.Done(): // Stop requested
		player.ensureStreamStopped()
		return
	}

	if !player.waitForActualStop(3 * time.Second) {
		log.Println("WARNING: Stream did not stop properly within timeout")
		return
	}

	player.mu.RLock()
	shouldContinue := player.isPlaying
	player.mu.RUnlock()

	if !shouldContinue {
		player.markStopped()
		player.NotifyChange()
		return
	}

	if player.GetMode() == ModeInternetRadio { // stream dropped, don't touch the queue
		log.Println("Internet radio stream ended")
		player.mu.Lock()
		player.stationTrack = ""
		player.mu.Unlock()
		player.markStopped()
		helper.SetComment(player.Client, "Not Playing.")
		player.NotifyChange()
		return
	}

	if player.IsRadio {
		ids := search.GetRandomTrackIDs(1)
		var err error
		if len(ids) == 0 {
			err = errors.New("no local tracks available")
		} else {
			err = player.Playlist.AddNext(strconv.Itoa(ids[0]))
		}
		if err != nil {
			helper.ChanMsg(player.Client, "<b style=\"color:red\">Error Adding Radio Track: </b>"+err.Error())
			log.Println("Radio failed to Playlist.AddNext a random track ID, stale database?: ", err)
		}
	}

	if player.Playlist.HasNext() {
		player.Playlist.Next()
		player.PlayCurrent()
	} else {
		player.requestStop()
		player.NotifyChange()
	}
}

func (player *Player) Play(path string) {
	if player.IsPlaying() {
		player.requestStop()
		player.waitForActualStop(3 * time.Second)
	}

	path = helper.StripHTMLTags(path)
	var err error
	if strings.HasPrefix(path, "http") {
		err = player.PlayYT(path)
	} else {
		err = player.PlayFile(path)
	}

	if err != nil {
		helper.ChanMsg(player.Client, "<b style=\"color:red\">Error: </b>"+err.Error())
		player.NotifyChange()
		return
	}

	player.markPlaying()
	player.NotifyChange()
	nowPlaying := player.NowPlaying()
	helper.ChanMsg(player.Client, nowPlaying)
	helper.SetComment(player.Client, nowPlaying)
	go player.WaitForStop()
}

func (player *Player) PlayNow(track string) error {
	player.Stop(true)
	err := player.Playlist.AddNext(track)
	if player.IsStopped() && err == nil {
		if !player.Playlist.HasNext() {
			player.PlayCurrent()
		} else {
			player.Playlist.Skip(1)
			player.PlayCurrent()
		}
	}

	return err
}

func (player *Player) NowPlaying() string {
	currentPath := player.Playlist.GetCurrentPath()
	currentHuman := player.Playlist.GetCurrentHuman()
	isRadio := player.IsRadio
	count := player.Playlist.Count()

	return messages.NowPlaying(currentPath, currentHuman, isRadio, count)
}

func (player *Player) Stop(shouldStop bool) {
	if shouldStop {
		player.requestStop()
	} else {
		player.markStopped()
	}
	player.mu.Lock()
	player.stationTrack = ""
	player.mu.Unlock()

	if player.stream != nil {
		player.ensureStreamStopped()
		helper.SetComment(player.Client, "Not Playing.")

		if !player.waitForActualStop(3 * time.Second) {
			log.Println("WARNING: Stream did not stop properly within timeout")
		}
	}
	player.NotifyChange()
}

func (player *Player) PlayFile(path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		log.Println("[Error] file not found:", path)
		return errors.New("not found")
	}

	player.stream = gumbleffmpeg.New(player.Client, gumbleffmpeg.SourceFile(path))
	player.stream.Volume = player.Volume
	err := player.stream.Play()
	return err
}

func (player *Player) Skip(amount int) {
	if player.Playlist.HasNext() && !player.IsRadio {
		player.Stop(true)
		player.Playlist.Skip(amount)
		player.PlayCurrent()
	} else if player.IsRadio {
		player.Stop(false)
	} else {
		player.Stop(true)
	}
}

// PlayYT streams a URL through ytdl
func (player *Player) PlayYT(url string) error {
	url = helper.StripHTMLTags(url)
	if !youtubedl.IsWhiteListedURL(url) {
		return errors.New("URL Doesn't Meet whitelist")
	}

	player.stream = gumbleffmpeg.New(player.Client, youtubedl.GetYtDLSource(url))
	player.stream.Volume = player.Volume
	err := player.stream.Play()
	return err
}

// PlayStation switches to internet radio mode and starts streaming the provided station.
func (player *Player) PlayStation(station radio.Station) error {
	if err := radio.ValidateURL(station.URL); err != nil {
		return err
	}
	if station.UseYtDLP && !youtubedl.IsWhiteListedURL(station.URL) {
		return errors.New("station URL doesn't meet the yt-dlp whitelist")
	}

	player.Stop(true)
	player.mu.Lock()
	player.mode = ModeInternetRadio
	st := station
	player.activeStation = &st
	player.stationTrack = ""
	player.mu.Unlock()

	var source gumbleffmpeg.Source
	var closeOnErr func()
	if station.UseYtDLP {
		source = youtubedl.GetYtDLSource(station.URL)
	} else {
		onTrack := func(title string) {
			player.mu.Lock()
			active := player.mode == ModeInternetRadio && player.activeStation != nil && player.activeStation.ID == st.ID
			if active {
				player.stationTrack = title
			}
			player.mu.Unlock()
			if !active {
				return
			}
			player.NotifyChange()
			msg := radioNowPlaying(st, title)
			helper.ChanMsg(player.Client, msg)
			helper.SetComment(player.Client, msg)
		}
		rc, err := radio.OpenStream(context.Background(), station.URL, onTrack)
		if errors.Is(err, radio.ErrPlaylistStream) {
			source = gumbleffmpeg.SourceFile(station.URL)
		} else if err != nil {
			player.NotifyChange()
			return err
		} else {
			source = gumbleffmpeg.SourceReader(rc)
			closeOnErr = func() { _ = rc.Close() }
		}
	}
	player.stream = gumbleffmpeg.New(player.Client, source)
	player.stream.Volume = player.Volume
	if err := player.stream.Play(); err != nil {
		if closeOnErr != nil {
			closeOnErr()
		}
		player.NotifyChange()
		return err
	}

	player.markPlaying()
	player.NotifyChange()
	msg := radioNowPlaying(station, player.GetStationTrack())
	helper.ChanMsg(player.Client, msg)
	helper.SetComment(player.Client, msg)
	go player.WaitForStop()
	return nil
}

func radioNowPlaying(station radio.Station, track string) string {
	var b strings.Builder
	b.WriteString("<h2><u>Now Playing</u></h2><table><tr><td><b>Internet Radio:</b> ")
	b.WriteString(html.EscapeString(station.Name))
	b.WriteString("</td></tr>")
	if track != "" {
		b.WriteString("<tr><td><b>Track:</b> " + html.EscapeString(track) + "</td></tr>")
	}
	if station.Genre != "" {
		b.WriteString("<tr><td>" + html.EscapeString(station.Genre) + "</td></tr>")
	}
	b.WriteString("</table>")
	return b.String()
}

// Resume resumes playback for the current mode (re-tunes the station or plays the current queue item).
func (player *Player) Resume() error {
	if player.IsPlaying() {
		return nil
	}
	if player.GetMode() == ModeInternetRadio {
		st := player.GetActiveStation()
		if st == nil {
			return errors.New("pick a station first")
		}
		return player.PlayStation(*st)
	}
	if player.Playlist.IsEmpty() {
		return errors.New("the queue is empty")
	}
	player.PlayCurrent()
	return nil
}

// SkipNext skips the current queue track (picking a new random track in local shuffle mode).
func (player *Player) SkipNext() error {
	if player.GetMode() == ModeInternetRadio {
		return errors.New("skip is not available in internet radio mode")
	}
	if player.IsRadio {
		ids := search.GetRandomTrackIDs(1)
		if len(ids) == 0 {
			return errors.New("no local tracks available")
		}
		return player.PlayNow(strconv.Itoa(ids[0]))
	}
	player.Skip(1)
	return nil
}

// SetLocalRadio enables or disables shuffling random local tracks forever.
func (player *Player) SetLocalRadio(enabled bool) error {
	if enabled {
		ids := search.GetRandomTrackIDs(1)
		if len(ids) == 0 {
			return errors.New("no local tracks available (media.db missing?)")
		}
		player.EnsureQueueMode()
		player.IsRadio = true
		if !player.IsPlaying() {
			if err := player.PlayNow(strconv.Itoa(ids[0])); err != nil {
				return err
			}
		}
	} else {
		player.IsRadio = false
	}
	player.NotifyChange()
	return nil
}

// IsLocalRadio reports whether local shuffle radio is enabled.
func (player *Player) IsLocalRadio() bool {
	return player.IsRadio
}

// PlayAt jumps to the absolute queue index and starts playing it.
func (player *Player) PlayAt(index int) error {
	player.EnsureQueueMode()
	if index < 0 || index >= player.Playlist.Size() {
		return playlist.ErrInvalidIndex
	}
	player.Stop(true)
	if err := player.Playlist.JumpTo(index); err != nil {
		return err
	}
	player.PlayCurrent()
	return nil
}

// QueueEntries adds entries to the queue. where is QueueEnd, QueueNext or QueueNow.
// Playback is started automatically when nothing else was pending in the queue.
func (player *Player) QueueEntries(entries []playlist.Entry, where string) error {
	if len(entries) == 0 {
		return errors.New("nothing to queue")
	}
	player.IsRadio = false // explicitly queued music takes over from local shuffle

	switch where {
	case QueueNow:
		player.EnsureQueueMode()
		player.Stop(true)
		wasEmpty := player.Playlist.IsEmpty()
		player.Playlist.QueueEntriesNext(entries)
		if !wasEmpty {
			player.Playlist.Next()
		}
		player.PlayCurrent()
	case QueueNext, QueueEnd, "":
		wasEmpty := player.Playlist.IsEmpty()
		idle := wasEmpty || !player.Playlist.HasNext()
		if where == QueueNext {
			player.Playlist.QueueEntriesNext(entries)
		} else {
			player.Playlist.QueueEntries(entries)
		}
		if player.GetMode() == ModeQueue && idle && !player.IsPlaying() {
			if !wasEmpty {
				player.Playlist.Next()
			}
			player.PlayCurrent()
		}
	default:
		return errors.New("unknown queue position: " + where)
	}
	player.NotifyChange()
	return nil
}

// QueueSnapshot returns the current and upcoming queue items (see playlist.List.Snapshot).
func (player *Player) QueueSnapshot(max int) ([]playlist.Item, int, int) {
	return player.Playlist.Snapshot(max)
}

// RemoveQueueItem removes an upcoming queue item by absolute index.
func (player *Player) RemoveQueueItem(index int) error {
	err := player.Playlist.RemoveAt(index)
	player.NotifyChange()
	return err
}

// MoveQueueItem reorders an upcoming queue item.
func (player *Player) MoveQueueItem(from, to int) error {
	err := player.Playlist.Move(from, to)
	player.NotifyChange()
	return err
}

// ClearQueue clears the upcoming tracks, or everything (stopping queue playback) when all is true.
func (player *Player) ClearQueue(all bool) {
	if all {
		if player.GetMode() == ModeQueue {
			player.Stop(true)
		}
		player.Playlist.ClearAll()
	} else {
		player.Playlist.ClearUpcoming()
	}
	player.NotifyChange()
}

func (player *Player) SetVolume(value float32) {
	player.Volume = value
	player.Config.Volume = value
	if player.stream != nil {
		player.stream.Volume = value
	}
	player.NotifyChange()
}

// GetVolume returns the current volume (0.0 - 1.0)
func (player *Player) GetVolume() float32 {
	return player.Volume
}

// markPlaying marks the player as actively playing
func (player *Player) markPlaying() {
	player.mu.Lock()
	defer player.mu.Unlock()

	// Reset context for new playback session
	if player.stopCtx.Err() != nil {
		player.stopCtx, player.stopCancel = context.WithCancel(context.Background())
	}
	player.isPlaying = true
}

// requestStop signals that playback should stop
func (player *Player) requestStop() {
	player.mu.Lock()
	defer player.mu.Unlock()
	player.isPlaying = false
	player.stopCancel()
}

// markStopped marks the player as stopped without requesting a stop
func (player *Player) markStopped() {
	player.mu.Lock()
	defer player.mu.Unlock()
	player.isPlaying = false
}

// ensureStreamStopped aggressively stops the stream if it's running
func (player *Player) ensureStreamStopped() {
	if player.stream != nil && player.stream.State() == gumbleffmpeg.StatePlaying {
		player.stream.Stop() //#nosec G104 -- Only error this will respond with is stream not playing.
	}
}

// waitForActualStop waits for the stream to actually stop for the supplied timeout
func (player *Player) waitForActualStop(timeout time.Duration) bool {
	if player.stream == nil {
		return true
	}

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if player.stream.State() == gumbleffmpeg.StateStopped {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}

	return player.stream.State() == gumbleffmpeg.StateStopped
}

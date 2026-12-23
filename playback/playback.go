package playback

import (
	"errors"
	"html"
	"log"
	"sync"

	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/messages"
	"github.com/iotku/mumzic/playlist"
	"layeh.com/gumble/gumble"
	"layeh.com/gumble/gumble/MumbleProto"
)

const (
	voiceTargetID    = 2
	maxRadioFailures = 5 // Radio gives up after this many unplayable tracks in a row
)

// ErrNoLocalTracks is returned when a random track is needed, but there aren't any.
var ErrNoLocalTracks = errors.New("no local tracks available")

// Player plays the tracks of a playlist one after another.
//
// All methods are safe for concurrent use. mu is held for the whole of each change, such as stopping one track and
// starting the next, so they can't get in the way of each other. Slow operations (yt-dlp, downloading artwork) must
// be done without holding it. Messages may be sent, as that only adds them to a queue.
type Player struct {
	client *gumble.Client

	mu       sync.Mutex
	config   database.Config
	list     playlist.List
	stream   stream // nil if nothing is playing
	isRadio  bool
	failures int // unplayable tracks in a row
	targets  []*gumble.User

	// Replaced for testing
	newStream  func(track playlist.Track) (stream, error)
	random     func() (playlist.Track, error)
	nowPlaying func(track playlist.Track, isRadio bool, count int) string
	say        func(msg string)
	setComment func(comment string)
}

func NewPlayer(client *gumble.Client, config database.Config) *Player {
	return &Player{
		client: client,
		config: config,
		newStream: func(track playlist.Track) (stream, error) {
			return newFfmpegStream(client, track)
		},
		random: randomTrack,
		nowPlaying: func(track playlist.Track, isRadio bool, count int) string {
			return messages.NowPlaying(track.Path, track.Human, isRadio, count)
		},
		say:        func(msg string) { helper.ChanMsg(client, msg) },
		setComment: func(comment string) { helper.SetComment(client, comment) },
	}
}

func randomTrack() (playlist.Track, error) {
	tracks, err := playlist.Random(1)
	if err != nil {
		return playlist.Track{}, err
	}
	if len(tracks) == 0 {
		return playlist.Track{}, ErrNoLocalTracks
	}
	return tracks[0], nil
}

// Resume plays the current track, or the one after it if that has already finished. Does nothing during playback.
func (player *Player) Resume() {
	player.mu.Lock()
	defer player.mu.Unlock()

	if player.stream != nil {
		return
	}
	if player.list.IsFinished() {
		player.list.Skip(1)
	}
	player.play()
}

// Enqueue adds tracks to the end of the playlist and starts playback if necessary.
func (player *Player) Enqueue(tracks ...playlist.Track) {
	player.mu.Lock()
	defer player.mu.Unlock()

	// When we've stopped at the last track, continue with the new ones rather than repeating it
	_, hasCurrent := player.list.Current()
	isDone := hasCurrent && (player.list.IsFinished() || (!player.list.IsPending() && player.list.Upcoming() == 0))
	player.list.Add(tracks...)
	if player.stream != nil {
		return
	}
	if isDone {
		player.list.Skip(1)
	}
	player.play()
}

// EnqueueNext adds a track to be played after the current one.
func (player *Player) EnqueueNext(track playlist.Track) {
	player.mu.Lock()
	defer player.mu.Unlock()
	player.list.AddNext(track)
}

// PlayNow replaces the current track.
func (player *Player) PlayNow(track playlist.Track) {
	player.mu.Lock()
	defer player.mu.Unlock()

	player.stop()
	player.list.Interrupt(track)
	player.play()
}

// Skip moves ahead by amount tracks. If there are less than that it only skips one, so a typo doesn't throw away the
// whole playlist. It returns how many tracks were skipped and how many there were to skip to.
func (player *Player) Skip(amount int) (skipped, available int) {
	player.mu.Lock()
	defer player.mu.Unlock()

	player.stop()
	if player.isRadio { // never runs out of tracks
		player.playNext()
		return 1, amount
	}
	available = player.list.Upcoming()

	skipped = player.list.Skip(amount)
	if skipped == 0 {
		player.finish()
		return skipped, available
	}
	player.play()
	return skipped, available
}

// Stop ends playback and radio mode.
func (player *Player) Stop() {
	player.mu.Lock()
	defer player.mu.Unlock()

	player.isRadio = false
	if player.stream != nil {
		player.stop()
		player.setComment("Not Playing.")
	}
}

// EnableRadio keeps playing random tracks whenever the playlist runs out.
func (player *Player) EnableRadio() error {
	player.mu.Lock()
	defer player.mu.Unlock()

	if _, err := player.random(); err != nil {
		return err
	}
	player.isRadio = true
	player.failures = 0
	if player.stream != nil {
		return nil
	}
	if player.list.IsPending() {
		player.play()
	} else {
		player.playNext()
	}
	return nil
}

// DisableRadio returns whether radio mode was enabled before.
func (player *Player) DisableRadio() bool {
	player.mu.Lock()
	defer player.mu.Unlock()

	wasRadio := player.isRadio
	player.isRadio = false
	return wasRadio
}

// play starts the current track, moving on to the following ones for as long as they fail to start.
func (player *Player) play() {
	for {
		track, ok := player.list.Current()
		if !ok {
			return
		}

		s, err := player.newStream(track)
		if err == nil {
			s.SetVolume(player.config.Volume)
			err = s.Play()
		}
		player.list.MarkStarted()
		if err == nil {
			player.stream = s
			go player.watch(s, track)
			go player.announce(s, track, player.isRadio, len(player.list.Remaining()))
			return
		}

		player.reportFailure(track, err)
		if !player.advance() {
			player.finish()
			return
		}
	}
}

// playNext plays the track after the current one, if there is any.
func (player *Player) playNext() {
	if player.advance() {
		player.play()
	} else {
		player.finish()
	}
}

// advance makes the next track the current one and returns whether there was any.
func (player *Player) advance() bool {
	if player.list.Upcoming() > 0 {
		return player.list.Skip(1) == 1
	}
	if !player.isRadio {
		return false
	}

	if player.failures >= maxRadioFailures {
		player.isRadio = false
		player.say("Disabled Radio Mode, too many tracks could not be played.")
		return false
	}
	track, err := player.random()
	if err != nil {
		player.isRadio = false
		player.say("Disabled Radio Mode: " + html.EscapeString(err.Error()))
		return false
	}
	player.list.MarkFinished()
	player.list.Interrupt(track)
	return true
}

// finish is called when there is nothing left to play.
func (player *Player) finish() {
	player.list.MarkFinished()
	player.setComment("Not Playing.")
}

// stop ends the current stream. As it's no longer the current one, its watch won't continue with the next track.
func (player *Player) stop() {
	if player.stream == nil {
		return
	}
	s := player.stream
	player.stream = nil
	helper.LogErr(s.Stop(), "Stopping stream") // only fails if it has just ended by itself
}

// watch waits for a stream to end and continues with the next track, unless it was stopped.
func (player *Player) watch(s stream, track playlist.Track) {
	s.Wait()

	player.mu.Lock()
	defer player.mu.Unlock()
	if player.stream != s {
		return
	}
	player.stream = nil

	if s.Elapsed() == 0 {
		player.reportFailure(track, errors.New("could not be played"))
	} else {
		player.failures = 0
	}
	player.playNext()
}

func (player *Player) reportFailure(track playlist.Track, err error) {
	player.failures++
	log.Printf("[error] playing %q: %v\n", track.Path, err)
	player.say(`<b style="color:red">Error: </b>` + html.EscapeString(track.Human+": "+err.Error()))
}

// announce tells everyone what's playing. Getting the artwork may take longer than it takes for someone to skip.
func (player *Player) announce(s stream, track playlist.Track, isRadio bool, count int) {
	message := player.nowPlaying(track, isRadio, count)

	player.mu.Lock()
	defer player.mu.Unlock()
	if player.stream == s {
		player.say(message)
		player.setComment(message)
	}
}

// Remaining returns the tracks which haven't finished playing.
func (player *Player) Remaining() []playlist.Track {
	player.mu.Lock()
	defer player.mu.Unlock()
	return player.list.Remaining()
}

func (player *Player) Volume() float32 {
	player.mu.Lock()
	defer player.mu.Unlock()
	return player.config.Volume
}

func (player *Player) SetVolume(value float32) {
	player.mu.Lock()
	defer player.mu.Unlock()

	player.config.Volume = value
	if player.stream != nil {
		player.stream.SetVolume(value)
	}
}

// SaveConfig writes the volume and current channel to the configuration database.
func (player *Player) SaveConfig() error {
	path := helper.ChannelPath(player.client)

	player.mu.Lock()
	defer player.mu.Unlock()
	player.config.SetChannelPath(path)
	return player.config.Save()
}

// LoadPlaylist restores the playlist written by SavePlaylist, without playing it.
func (player *Player) LoadPlaylist(dataDir string) error {
	player.mu.Lock()
	defer player.mu.Unlock()
	return player.list.Load(dataDir, player.config.Hostname)
}

// SavePlaylist writes the remaining tracks to disk.
func (player *Player) SavePlaylist(dataDir string) error {
	player.mu.Lock()
	defer player.mu.Unlock()
	return player.list.Save(dataDir, player.config.Hostname)
}

// AddTarget sends audio directly to a user, no matter which channel they're in.
func (player *Player) AddTarget(username string) {
	user := helper.FindUser(player.client, username)
	if user == nil {
		return
	}

	player.mu.Lock()
	defer player.mu.Unlock()
	player.removeTarget(user.Session)
	player.targets = append(player.targets, user)
	player.updateTargets()
}

// RemoveTarget undoes AddTarget. This also needs to be called for users who disconnect.
func (player *Player) RemoveTarget(session uint32) {
	player.mu.Lock()
	defer player.mu.Unlock()
	if player.removeTarget(session) {
		player.updateTargets()
	}
}

// removeTarget compares sessions, as all unregistered users share the same UserID
func (player *Player) removeTarget(session uint32) bool {
	for i, target := range player.targets {
		if target.Session == session {
			player.targets = append(player.targets[:i:i], player.targets[i+1:]...)
			return true
		}
	}
	return false
}

// UpdateTargets needs to be called whenever the bot has changed channels, as targets include the current one.
func (player *Player) UpdateTargets() {
	player.mu.Lock()
	defer player.mu.Unlock()
	player.updateTargets()
}

func (player *Player) updateTargets() {
	if len(player.targets) == 0 {
		player.client.VoiceTarget = nil
		return
	}

	id := uint32(voiceTargetID)
	packet := MumbleProto.VoiceTarget{Id: &id}
	player.client.Do(func() {
		if channel := player.client.Self.Channel; channel != nil {
			packet.Targets = append(packet.Targets, &MumbleProto.VoiceTarget_Target{ChannelId: &channel.ID})
		}
	})
	for _, target := range player.targets {
		packet.Targets = append(packet.Targets, &MumbleProto.VoiceTarget_Target{Session: []uint32{target.Session}})
	}

	helper.LogErr(player.client.Conn.WriteProto(&packet), "Voice target")
	player.client.VoiceTarget = &gumble.VoiceTarget{ID: id}
}

package commands

import (
	"fmt"
	"html"
	"log"
	"math"
	"runtime/debug"
	"strconv"

	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/messages"
	"github.com/iotku/mumzic/playback"
	"github.com/iotku/mumzic/playlist"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
	"layeh.com/gumble/gumble"
)

const maxWaiting = 16 // commands which may wait in line before we refuse any more

// Dispatcher runs the commands sent by users in the order they've been received.
//
// Commands adding tracks may take several seconds to look them up, so these have their own queue in order to not
// delay the others.
type Dispatcher struct {
	client   *gumble.Client
	player   *playback.Player
	prefix   string
	maxLines int

	immediate chan func()
	lookups   chan func()
}

// request is a single command sent by a user
type request struct {
	*Dispatcher
	command, arg string
	isPrivate    bool
	sender       string
}

func NewDispatcher(client *gumble.Client, player *playback.Player, config database.Config) *Dispatcher {
	dispatcher := &Dispatcher{
		client:    client,
		player:    player,
		prefix:    config.Prefix,
		maxLines:  max(config.MaxLines, 1),
		immediate: make(chan func(), maxWaiting),
		lookups:   make(chan func(), maxWaiting),
	}
	go work(dispatcher.immediate)
	go work(dispatcher.lookups)
	return dispatcher
}

func work(jobs <-chan func()) {
	for job := range jobs {
		run(job)
	}
}

// run keeps a bug in a single command from taking down the whole bot
func run(job func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[error] command panicked: %v\n%s", r, debug.Stack())
		}
	}()
	job()
}

// Dispatch runs the command contained in msg, if there is any. It doesn't wait for the command to complete.
func (dispatcher *Dispatcher) Dispatch(msg string, isPrivate bool, sender string) {
	command, arg := parseCommand(msg, dispatcher.client.Self.Name, dispatcher.prefix, isPrivate)
	if command == "" {
		return
	}

	req := &request{Dispatcher: dispatcher, command: command, arg: arg, isPrivate: isPrivate, sender: sender}
	jobs, job := dispatcher.immediate, req.run
	if lookup := req.lookup(); lookup != nil {
		jobs, job = dispatcher.lookups, lookup
	}

	select {
	case jobs <- job:
	default:
		req.reply("Too many requests, please try again later.")
	}
}

// reply answers in the same way the command was received. msg may contain HTML.
func (req *request) reply(msg string) {
	helper.MsgDispatch(req.client, req.isPrivate, req.sender, msg)
}

func (req *request) replyError(prefix string, err error) {
	req.reply(prefix + html.EscapeString(err.Error()))
}

// lookup returns the function for commands which add tracks, or nil for any other
func (req *request) lookup() func() {
	switch req.command {
	case "play", "add":
		if req.arg != "" {
			return req.add
		}
	case "playnow":
		return req.playNow
	case "playnext", "addnext":
		return req.addNext
	case "rand", "random":
		return req.addRandom
	}
	return nil
}

func (req *request) run() {
	switch req.command {
	case "play", "add":
		req.player.Resume()
	case "stop":
		req.player.Stop()
	case "skip", "next":
		req.skip()
	case "vol", "volume":
		req.volume()
	case "list":
		req.list()
	case "retarget":
		req.player.UpdateTargets()
		req.reply("Updated audio targets.")
	case "target":
		req.player.AddTarget(req.sender)
	case "untarget":
		if user := helper.FindUser(req.client, req.sender); user != nil {
			req.player.RemoveTarget(user.Session)
		}
	case "help":
		req.reply("https://github.com/iotku/mumzic/blob/master/USAGE.md")
	case "radio":
		req.toggleRadio()
	case "search", "find":
		req.find()
	case "saveconf":
		if err := req.player.SaveConfig(); err != nil {
			req.replyError("Error: ", err)
			return
		}
		req.reply("Saved configuration.")
	case "reload":
		if err := youtubedl.LoadAllowedURLPrefixesFromFile(); err != nil {
			req.replyError("Keeping the previous whitelist: ", err)
			return
		}
		req.reply("Reloaded whitelist.")
	case "more":
		req.reply(messages.GetMoreTable(req.sender, req.maxLines))
	case "less":
		req.reply(messages.GetLessTable(req.sender, req.maxLines))
	case "summon":
		req.summon()
	case "uinfo":
		req.reply(req.client.Self.Hash)
	}
}

func (req *request) add() {
	track, err := playlist.Resolve(req.arg)
	if err != nil {
		req.replyError("Not Added: ", err)
		return
	}
	req.reply("Queued: " + html.EscapeString(track.Human))
	if req.player.DisableRadio() {
		req.reply("Disabled Radio Mode.")
	}
	req.player.Enqueue(track)
}

func (req *request) playNow() {
	track, err := playlist.Resolve(req.arg)
	if err != nil {
		req.replyError("Not Added: ", err)
		return
	}
	req.player.PlayNow(track)
}

func (req *request) addNext() {
	track, err := playlist.Resolve(req.arg)
	if err != nil {
		req.replyError("Not Added: ", err)
		return
	}
	req.player.EnqueueNext(track)
	req.reply("Added: " + html.EscapeString(track.Human))
}

func (req *request) addRandom() {
	amount, err := strconv.Atoi(req.arg)
	if err != nil {
		amount = 1
	}
	tracks, err := playlist.Random(min(max(amount, 1), req.maxLines))
	if err == nil && len(tracks) == 0 {
		err = playback.ErrNoLocalTracks
	}
	if err != nil {
		req.replyError("Not Added: ", err)
		return
	}

	output := messages.MakeTable("Randomly Added")
	for _, track := range tracks {
		output.AddRow("Added: <b>" + html.EscapeString(track.Human) + "</b>")
	}
	req.reply(output.String())
	req.player.Enqueue(tracks...)
}

func (req *request) skip() {
	amount := 1
	if req.arg != "" {
		var err error
		if amount, err = strconv.Atoi(req.arg); err != nil || amount < 1 {
			req.reply("Invalid amount of tracks to skip, must be 1 or more.")
			return
		}
	}

	skipped, available := req.player.Skip(amount)
	if skipped == 1 && amount > available && available > 0 {
		req.reply(tooManySkipped(available))
	}
}

func tooManySkipped(available int) string {
	if available == 1 {
		return "Only 1 track left, so I skipped just one."
	}
	return fmt.Sprintf("Only %d tracks left, so I skipped just one.", available)
}

func (req *request) toggleRadio() {
	if req.player.DisableRadio() {
		req.reply("Disabled Radio Mode.")
		return
	}
	if err := req.player.EnableRadio(); err != nil {
		req.replyError("Can't enable Radio Mode: ", err)
		return
	}
	req.reply("Enabled Radio Mode, Shuffling forever.")
}

// summon moves the bot to the channel of the sender. Targets are updated once the server has actually moved us.
func (req *request) summon() {
	var channel *gumble.Channel
	req.client.Do(func() {
		if user := req.client.Users.Find(req.sender); user != nil {
			channel = user.Channel
		}
	})
	if channel != nil {
		helper.Move(req.client, channel)
	}
}

func (req *request) volume() {
	if req.arg != "" {
		value, err := strconv.Atoi(req.arg)
		if err != nil || value <= 0 || value > 100 {
			req.reply("Invalid Volume: Valid range <b>[1-100]</b>")
			return
		}
		req.player.SetVolume(0.01 * float32(value))
	}
	req.reply("Current Volume: " + strconv.Itoa(volumePercent(req.player.Volume())))
}

func volumePercent(volume float32) int {
	return int(math.Round(float64(volume) * 100))
}

func (req *request) list() {
	tracks := req.player.Remaining()
	rows := make([]string, len(tracks))
	for i, track := range tracks {
		rows[i] = html.EscapeString(track.Human)
	}

	output := messages.MakeTable("Playlist", "# Track Name")
	messages.SaveMoreRows(req.sender, req.maxLines, rows, output)
	output.AddRow("---")
	output.AddRow(strconv.Itoa(len(tracks)) + " Track(s) queued.")
	req.reply(output.String())
}

func (req *request) find() {
	if req.arg == "" {
		req.reply("Nothing to search for, please provide an artist or title.")
		return
	}
	results, hasMore, err := search.FindArtistTitle(req.arg)
	if err != nil {
		req.replyError("Search failed: ", err)
		return
	}
	for i := range results {
		results[i] = html.EscapeString(results[i])
	}

	output := messages.MakeTable("Search Results")
	messages.SaveMoreRows(req.sender, req.maxLines, results, output)
	if len(results) == 0 {
		output.AddRow("No local tracks found.")
	} else if hasMore {
		output.AddRow(fmt.Sprintf("Only the first %d results are available, try a more specific search.", search.MaxResults))
	}
	req.reply(output.String())
}

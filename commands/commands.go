package commands

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/messages"
	"github.com/iotku/mumzic/playback"
	"github.com/iotku/mumzic/playlist"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
)

// DefaultMaxChatAdd limits how many tracks can be queued from a single chat command.
const DefaultMaxChatAdd = 3

func IsCommand(message string, isPrivate bool, username string, config *database.Config) bool {
	message = strings.TrimSpace(message)
	return strings.HasPrefix(message, config.Prefix) || strings.HasPrefix(message, username) || isPrivate
}

func CommandDispatch(player *playback.Player, msg string, isPrivate bool, sender string) {
	helper.DebugPrintln("IsPlaying:", player.IsPlaying(), "Len:", player.Playlist.Size(), "Count", player.Playlist.Count(), "PlPos:", player.Playlist.GetPosition(), "HasNext:", player.Playlist.HasNext())
	command, arg := getCommandAndArg(msg, player.Client.Self.Name, player.Config)
	defer player.NotifyChange() // keep the web UI in sync with chat commands

	if leavesInternetRadio(command) {
		player.EnsureQueueMode()
	}

	switch command {
	case "play", "add":
		play(arg, sender, isPrivate, player)
	case "playnow":
		playNow(player, sender, isPrivate, arg)
	case "playnext", "addnext":
		playNextCmd(player, sender, isPrivate, arg)
	case "stop":
		player.Stop(true)
	case "skip", "next":
		skip(player, sender, isPrivate, arg)
	case "vol", "volume":
		vol(player, sender, isPrivate, arg)
	case "list":
		list(player, sender, isPrivate)
	case "retarget":
		player.TargetUsers()
	case "target":
		player.AddTarget(sender)
	case "untarget":
		player.RemoveTarget(sender)
	case "help":
		helper.MsgDispatch(player.Client, isPrivate, sender,
			"https://github.com/iotku/mumzic/blob/master/USAGE.md")
	case "rand", "random":
		rand(player, sender, isPrivate, arg)
	case "radio":
		toggleRadio(player, sender, isPrivate)
	case "search", "find":
		find(player, sender, isPrivate, arg)
	case "saveconf":
		player.Config.Channel = player.Client.Self.Channel.Name
		player.Config.Save()
	case "reload":
		helper.LogErr(youtubedl.LoadAllowedURLPrefixesFromFile(), "YTDL Reload")
	case "more":
		helper.MsgDispatch(player.Client, isPrivate, sender, messages.GetMoreTable(sender, player.Config.MaxLines))
	case "less":
		helper.MsgDispatch(player.Client, isPrivate, sender, messages.GetLessTable(sender, player.Config.MaxLines))
	case "summon":
		joinUserChannel(player, sender)
	case "uinfo":
		helper.MsgDispatch(player.Client, isPrivate, sender, player.Client.Self.Hash)
	}
}

// leavesInternetRadio reports whether a command should switch the player back from internet radio to queue mode.
func leavesInternetRadio(command string) bool {
	switch command {
	case "play", "add", "playnow", "skip", "next", "rand", "random", "radio":
		return true
	}
	return false
}

func skip(player *playback.Player, sender string, isPrivate bool, arg string) {
	if player.IsRadio {
		playNow(player, sender, isPrivate, strconv.Itoa(search.GetRandomTrackIDs(1)[0]))
		return
	}

	value, err := strconv.Atoi(arg)
	if err != nil {
		player.Skip(1)
	} else {
		player.Skip(value)
	}
}

func playNow(player *playback.Player, sender string, isPrivate bool, track string) {
	if entries, handled, err := resolveChatEntries(track, DefaultMaxChatAdd); handled {
		if err != nil {
			helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
			return
		}
		if err := player.QueueEntries(entries, playback.QueueNow); err != nil {
			helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
			return
		}
		helper.MsgDispatch(player.Client, isPrivate, sender, formatQueuedMsg("Playing", entries))
		return
	}

	err := player.PlayNow(track)
	if err != nil {
		helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
		return
	}
}

func playNextCmd(player *playback.Player, sender string, isPrivate bool, arg string) {
	if entries, handled, err := resolveChatEntries(arg, DefaultMaxChatAdd); handled {
		if err != nil {
			helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
			return
		}
		if err := player.QueueEntries(entries, playback.QueueNext); err != nil {
			helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
			return
		}
		helper.MsgDispatch(player.Client, isPrivate, sender, formatQueuedMsg("Added next", entries))
		return
	}

	err := player.Playlist.AddNext(arg)
	if err != nil {
		helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
		return
	}
	helper.MsgDispatch(player.Client, isPrivate, sender, "Added: "+player.Playlist.GetNextHuman())
}

func toggleRadio(player *playback.Player, sender string, isPrivate bool) {
	if !player.IsRadio {
		helper.MsgDispatch(player.Client, isPrivate, sender, "Enabled Radio Mode, Shuffling forever.")
		player.IsRadio = true
		if !player.IsPlaying() {
			playNow(player, sender, isPrivate, strconv.Itoa(search.GetRandomTrackIDs(1)[0]))
		}
	} else {
		player.IsRadio = false
		helper.MsgDispatch(player.Client, isPrivate, sender, "Disabled Radio Mode.")
	}
}

func joinUserChannel(player *playback.Player, sender string) {
	client := player.Client
	user := client.Users.Find(sender)
	if user == nil || user.Channel == nil {
		return
	}

	chanTarget := user.Channel

	client.Self.Move(chanTarget)
	if client.Self.Channel == chanTarget {
		player.TargetUsers()
	}
}

func getCommandAndArg(msg, name string, conf *database.Config) (command, arg string) {
	var skipUserName = 0
	msg = strings.TrimSpace(msg)
	if strings.HasPrefix(msg, conf.Prefix) {
		msg = msg[len(conf.Prefix):]
	} else if strings.HasPrefix(msg, name) {
		skipUserName = 1
	}

	split := strings.Split(msg, " ")
	for i := 1 + skipUserName; i < len(split); i++ {
		arg += split[i] + " "
	}
	if strings.HasPrefix(msg, name) && len(split) == 1 {
		return "", ""
	}
	return strings.ToLower(split[skipUserName]), strings.TrimSpace(arg)
}

func play(id string, sender string, isPrivate bool, player *playback.Player) {
	if id == "" {
		player.PlayCurrent() // returns if playing already
		return
	}

	if entries, handled, err := resolveChatEntries(id, DefaultMaxChatAdd); handled {
		if err != nil {
			helper.MsgDispatch(player.Client, isPrivate, sender, err.Error())
			return
		}
		if err := player.QueueEntries(entries, playback.QueueEnd); err != nil {
			helper.MsgDispatch(player.Client, isPrivate, sender, err.Error())
			return
		}
		helper.MsgDispatch(player.Client, isPrivate, sender, formatQueuedMsg("Queued", entries))
		return
	}

	var playNext bool
	if !player.Playlist.IsEmpty() && !player.Playlist.HasNext() {
		playNext = true
	}

	human, err := player.Playlist.AddToQueue(id)
	if err != nil {
		helper.MsgDispatch(player.Client, isPrivate, sender, err.Error())
		return
	}
	helper.MsgDispatch(player.Client, isPrivate, sender, "Queued: "+human)

	if player.IsRadio {
		toggleRadio(player, sender, isPrivate)
	}

	if !player.IsPlaying() && playNext {
		player.Skip(1)
	}
	player.PlayCurrent()
}

func vol(player *playback.Player, sender string, isPrivate bool, arg string) {
	if arg != "" {
		argInt, err := strconv.Atoi(arg)
		if err != nil || argInt <= 0 || argInt > 100 {
			helper.MsgDispatch(player.Client, isPrivate, sender, "Invalid Volume: Valid range <b>[1-100]</b>")
			return
		}
		player.SetVolume(0.01 * float32(argInt))
	}
	helper.MsgDispatch(player.Client, isPrivate, sender, "Current Volume: "+fmt.Sprintf("%d", int(math.Ceil(float64(player.Volume*100)))))
}

func list(player *playback.Player, sender string, isPrivate bool) {
	playlist := player.Playlist.GetList(player.Playlist.Count())

	output := messages.MakeTable("Playlist", "# Track Name")
	messages.SaveMoreRows(sender, player.Config.MaxLines, playlist, output)
	output.AddRow("---")
	output.AddRow(strconv.Itoa(player.Playlist.Count()) + " Track(s) queued.")

	helper.MsgDispatch(player.Client, isPrivate, sender, output.String())
}

func find(player *playback.Player, sender string, isPrivate bool, arg string) {
	results := search.FindArtistTitle(arg)

	output := messages.MakeTable("Search Results")
	messages.SaveMoreRows(sender, player.Config.MaxLines, results, output)

	helper.MsgDispatch(player.Client, isPrivate, sender, output.String())
}

func rand(player *playback.Player, sender string, isPrivate bool, arg string) {
	value, err := strconv.Atoi(arg)
	if err != nil || value < 1 {
		value = 1
	} else if value > player.Config.MaxLines {
		value = player.Config.MaxLines
	}

	plistOrigSize := player.Playlist.Size()
	hadNext := player.Playlist.HasNext()

	output := messages.MakeTable("Randomly Added")
	idList := search.GetRandomTrackIDs(value)
	for _, v := range idList {
		human := player.Playlist.QueueID(v)
		if human != "" {
			output.AddRow("Added: <b>" + human + "</b>")
		} else {
			output.AddRow("Error: <b>" + "failed to add ID#" + strconv.Itoa(v) + "</b>")
		}
	}
	helper.MsgDispatch(player.Client, isPrivate, sender, output.String())

	if !player.IsPlaying() && plistOrigSize == 0 {
		player.PlayCurrent()
	} else if !player.IsPlaying() && !hadNext {
		player.Skip(1)
	}
}

// parseIndexSelection parses comma-separated indices and dash ranges (e.g. "1,2,3", "1-3", "1, 4, 6")
// up to maxTracks items. Returns isSpec=false if the input is not an index/range specification.
func parseIndexSelection(spec string, maxTracks int) (indices []int, isSpec bool, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, false, nil
	}
	parts := strings.Split(spec, ",")
	for _, raw := range parts {
		part := strings.TrimSpace(raw)
		if part == "" {
			return nil, false, nil
		}
		if dash := strings.Index(part, "-"); dash >= 0 {
			if strings.Contains(part[dash+1:], "-") {
				return nil, false, nil
			}
			aStr := strings.TrimSpace(part[:dash])
			bStr := strings.TrimSpace(part[dash+1:])
			start, errA := strconv.Atoi(aStr)
			end, errB := strconv.Atoi(bStr)
			if errA != nil || errB != nil || start < 1 || end < 1 {
				return nil, false, nil
			}
			if start > end {
				return nil, true, fmt.Errorf("invalid range %d-%d", start, end)
			}
			for i := start; i <= end; i++ {
				indices = append(indices, i)
				if len(indices) > maxTracks {
					return nil, true, fmt.Errorf("too many tracks requested (max %d at once)", maxTracks)
				}
			}
		} else {
			n, errN := strconv.Atoi(part)
			if errN != nil || n < 1 {
				return nil, false, nil
			}
			indices = append(indices, n)
			if len(indices) > maxTracks {
				return nil, true, fmt.Errorf("too many tracks requested (max %d at once)", maxTracks)
			}
		}
	}
	return indices, true, nil
}

func splitURLAndSelection(arg string, maxTracks int) (rawURL string, indices []int, hasSelection bool, err error) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "http://") && !strings.HasPrefix(arg, "https://") {
		return "", nil, false, nil
	}
	space := strings.IndexAny(arg, " \t")
	if space < 0 {
		return arg, nil, false, nil
	}
	rawURL = arg[:space]
	rest := strings.TrimSpace(arg[space+1:])
	indices, isSpec, err := parseIndexSelection(rest, maxTracks)
	if !isSpec {
		return arg, nil, false, nil
	}
	return rawURL, indices, true, err
}

func isPlaylistURL(rawURL string) bool {
	return strings.Contains(rawURL, "/playlist") || (strings.Contains(rawURL, "list=") && !strings.Contains(rawURL, "v="))
}

func resolveChatEntries(arg string, maxTracks int) ([]playlist.Entry, bool, error) {
	if indices, isSpec, err := parseIndexSelection(arg, maxTracks); isSpec {
		if err != nil {
			return nil, true, err
		}
		if len(indices) == 1 {
			return nil, false, nil // preserve single-ID lookup + search fallback
		}
		entries := make([]playlist.Entry, 0, len(indices))
		for _, id := range indices {
			t, ok := search.GetTrack(id)
			if !ok {
				return nil, true, fmt.Errorf("track #%d not found", id)
			}
			entries = append(entries, playlist.Entry{Path: t.Path, Title: t.Human})
		}
		return entries, true, nil
	}

	rawURL, indices, hasSel, err := splitURLAndSelection(arg, maxTracks)
	if err != nil {
		return nil, true, err
	}
	if !hasSel && !isPlaylistURL(rawURL) {
		return nil, false, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	resolved, err := youtubedl.ResolveYtDL(ctx, rawURL, 1)
	if err != nil {
		return nil, true, err
	}

	if hasSel {
		entries := make([]playlist.Entry, 0, len(indices))
		for _, idx := range indices {
			if idx < 1 || idx > len(resolved) {
				return nil, true, fmt.Errorf("playlist index %d out of range (1-%d)", idx, len(resolved))
			}
			e := resolved[idx-1]
			entries = append(entries, playlist.Entry{Path: e.URL, Title: e.Title})
		}
		return entries, true, nil
	}

	limit := len(resolved)
	if limit > maxTracks {
		limit = maxTracks
	}
	entries := make([]playlist.Entry, 0, limit)
	for i := 0; i < limit; i++ {
		entries = append(entries, playlist.Entry{Path: resolved[i].URL, Title: resolved[i].Title})
	}
	return entries, true, nil
}

func formatQueuedMsg(verb string, entries []playlist.Entry) string {
	titles := make([]string, 0, len(entries))
	for _, e := range entries {
		titles = append(titles, e.Title)
	}
	return fmt.Sprintf("%s %d track(s): %s", verb, len(entries), strings.Join(titles, ", "))
}

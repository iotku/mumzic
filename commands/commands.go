package commands

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/messages"
	"github.com/iotku/mumzic/playback"
	"github.com/iotku/mumzic/search"
	"github.com/iotku/mumzic/youtubedl"
)

const noLocalTracks = "No local tracks available."

func IsCommand(message string, isPrivate bool, username string, config *database.Config) bool {
	message = strings.TrimSpace(message)
	return strings.HasPrefix(message, config.Prefix) || strings.HasPrefix(message, username) || isPrivate
}

func CommandDispatch(player *playback.Player, msg string, isPrivate bool, sender string) {
	helper.DebugPrintln("IsPlaying:", player.IsPlaying(), "Len:", len(player.Playlist.Playlist), "Count", player.Playlist.Count(), "PlPos:", player.Playlist.Position, "HasNext:", player.Playlist.HasNext())
	command, arg := getCommandAndArg(msg, player.Client.Self.Name, player.Config)

	switch command {
	case "play", "add":
		play(arg, sender, isPrivate, player)
	case "playnow":
		playNow(player, sender, isPrivate, arg)
	case "playnext", "addnext":
		err := player.Playlist.AddNext(arg)
		if err != nil {
			helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
			return
		}

		helper.MsgDispatch(player.Client, isPrivate, sender, "Added: "+player.Playlist.GetNextHuman())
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

func skip(player *playback.Player, sender string, isPrivate bool, arg string) {
	if player.IsRadio {
		id, ok := search.RandomTrackID()
		if !ok {
			player.IsRadio = false
			player.Stop(true)
			helper.MsgDispatch(player.Client, isPrivate, sender, noLocalTracks)
			return
		}
		playNow(player, sender, isPrivate, strconv.Itoa(id))
		return
	}

	value, err := strconv.Atoi(arg)
	if arg == "" {
		player.Skip(1)
	} else if err != nil || value < 1 {
		helper.MsgDispatch(player.Client, isPrivate, sender, "Invalid skip amount, must be 1 or more.")
	} else {
		player.Skip(value)
	}
}

func playNow(player *playback.Player, sender string, isPrivate bool, track string) {
	err := player.PlayNow(track)
	if err != nil {
		helper.MsgDispatch(player.Client, isPrivate, sender, "Not Added: "+err.Error())
		return
	}
}

func toggleRadio(player *playback.Player, sender string, isPrivate bool) {
	if !player.IsRadio {
		id, ok := search.RandomTrackID()
		if !ok {
			helper.MsgDispatch(player.Client, isPrivate, sender, noLocalTracks)
			return
		}
		helper.MsgDispatch(player.Client, isPrivate, sender, "Enabled Radio Mode, Shuffling forever.")
		player.IsRadio = true
		if !player.IsPlaying() {
			playNow(player, sender, isPrivate, strconv.Itoa(id))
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

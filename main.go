package main

import (
	"flag"
	"html"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/iotku/mumzic/commands"
	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/playback"
	"layeh.com/gumble/gumble"
	"layeh.com/gumble/gumbleutil"
)

// connectTimeout limits how long connecting may take, as gumble waits forever if the server stops responding
const connectTimeout = 45 * time.Second

// bot is everything that exists once we're connected to a server
type bot struct {
	client     *gumble.Client
	player     *playback.Player
	dispatcher *commands.Dispatcher
	dataDir    string
}

func main() {
	dataDir := os.Getenv("MUMZIC_DATA_DIR") // where config.db and playlists are kept
	if dataDir == "" {
		dataDir = "."
	}

	var current *bot
	var mu sync.Mutex // protects current, as signals may arrive at any time
	var once sync.Once
	cleanUp := func() {
		once.Do(func() {
			mu.Lock()
			defer mu.Unlock()
			if current != nil {
				current.save()
			}
			database.Close()
		})
	}

	// Capture shutdown signal (ctrl+c)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("Received shutdown signal")
		cleanUp()
		os.Exit(0)
	}()

	watchdog := time.AfterFunc(connectTimeout, func() {
		log.Println("Timed out while connecting to server")
		os.Exit(1)
	})

	gumbleutil.Main(gumbleutil.AutoBitrate, gumbleutil.Listener{
		Connect: func(e *gumble.ConnectEvent) {
			watchdog.Stop()
			mu.Lock()
			defer mu.Unlock()
			var err error
			if current, err = newBot(e.Client, flag.Lookup("server").Value.String(), dataDir); err != nil {
				log.Fatalln("Startup failed:", err)
			}
		},
		TextMessage: func(e *gumble.TextMessageEvent) {
			if e.Sender == nil {
				return
			}
			logMessage(e)
			current.dispatcher.Dispatch(plainText(e.Message), isPrivate(e), e.Sender.Name)
		},
		UserChange: func(e *gumble.UserChangeEvent) {
			if current == nil { // Users are announced before we're connected
				return
			}
			if e.Type.Has(gumble.UserChangeDisconnected) {
				current.player.RemoveTarget(e.User.Session)
			} else if e.User == e.Client.Self && e.Type.Has(gumble.UserChangeChannel) {
				current.player.UpdateTargets()
			}
		},
		Disconnect: func(e *gumble.DisconnectEvent) {
			log.Println("Disconnected:", e.Type, e.String)
			cleanUp()
			if e.Type == gumble.DisconnectError {
				os.Exit(1) // Signals that we should be restarted, unlike being kicked or banned
			}
		},
	})
}

func newBot(client *gumble.Client, hostname, dataDir string) (*bot, error) {
	if err := database.Open(dataDir); err != nil {
		return nil, err
	}
	config, err := database.LoadConfig(hostname)
	if err != nil {
		return nil, err
	}
	database.OpenMedia(config.SongDB)

	player := playback.NewPlayer(client, *config)
	helper.LogErr(player.LoadPlaylist(dataDir), "Previous playlist")

	if path, ok := config.ChannelPath(); ok {
		if channel := client.Channels.Find(path...); channel != nil {
			helper.Move(client, channel)
		}
	}

	return &bot{
		client:     client,
		player:     player,
		dispatcher: commands.NewDispatcher(client, player, *config),
		dataDir:    dataDir,
	}, nil
}

// save stops playback and writes everything needed to continue after a restart to disk
func (b *bot) save() {
	b.player.Stop()
	helper.LogErr(b.player.SavePlaylist(b.dataDir), "Shutdown")
	helper.LogErr(b.player.SaveConfig(), "Shutdown")
}

// isPrivate returns whether a message was sent to the bot itself, rather than to a channel or a tree of channels
func isPrivate(e *gumble.TextMessageEvent) bool {
	return len(e.Channels) == 0 && len(e.Trees) == 0
}

// plainText undoes the HTML formatting applied by Mumble clients
func plainText(message string) string {
	return html.UnescapeString(helper.StripHTMLTags(message))
}

func logMessage(e *gumble.TextMessageEvent) {
	if isPrivate(e) {
		log.Printf("DMSG (%s): %s", e.Sender.Name, e.Message)
	} else {
		log.Printf("CMSG %s: %s", e.Sender.Name, e.Message)
	}
}

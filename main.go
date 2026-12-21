package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/iotku/mumzic/commands"
	"github.com/iotku/mumzic/database"
	"github.com/iotku/mumzic/helper"
	"github.com/iotku/mumzic/playback"
	"github.com/iotku/mumzic/radio"
	"github.com/iotku/mumzic/webui"
	_ "github.com/mattn/go-sqlite3"
	"layeh.com/gumble/gumble"
	"layeh.com/gumble/gumbleutil"
)

func main() {
	webAddr := flag.String("web", "127.0.0.1:8080", "Local Web UI listen address (empty disables)")
	radiosFile := flag.String("radios", "radios.json", "Path to preset internet radio stations JSON file")

	var radioStore *radio.Store
	var channelPlayer *playback.Player
	var bConfig *database.Config
	var hostname, username string
	var webServer *webui.Server
	var httpServer *http.Server
	var cleanOnce sync.Once

	cleanUp := func() {
		cleanOnce.Do(func() {
			if webServer != nil {
				webServer.Close()
			}
			if httpServer != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if err := httpServer.Shutdown(ctx); err != nil {
					log.Println("Web UI shutdown error:", err)
				}
			}

			if bConfig != nil && channelPlayer != nil {
				if channelPlayer.Client != nil && channelPlayer.Client.Self != nil && channelPlayer.Client.Self.Channel != nil {
					bConfig.Channel = channelPlayer.Client.Self.Channel.Name
				}
				bConfig.Save()
			}

			if channelPlayer != nil && bConfig != nil {
				channelPlayer.Playlist.Save(bConfig.Hostname)
			}

			database.Close(database.ConfigDB)
			if database.MediaDB != nil {
				database.Close(database.MediaDB)
			}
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

	gumbleutil.Main(gumbleutil.AutoBitrate, gumbleutil.Listener{
		Connect: func(e *gumble.ConnectEvent) {
			hostname = getValueFromFlag(flag.Lookup("server"))
			username = getValueFromFlag(flag.Lookup("username"))
			bConfig = database.NewConfig(hostname)
			if e.Client.Channels.Find(bConfig.Channel) != nil {
				e.Client.Self.Move(e.Client.Channels.Find(bConfig.Channel))
			}

			channelPlayer = playback.NewPlayer(e.Client, bConfig)
			channelPlayer.Playlist.Load(bConfig.Hostname)
			log.Printf("audio player loaded! (%d files)\n", database.GetMaxID())

			if *webAddr != "" && httpServer == nil {
				if radioStore == nil {
					var err error
					radioStore, err = radio.LoadOrCreate(*radiosFile)
					if err != nil {
						log.Fatalf("Failed to load radio stations (%s): %v", *radiosFile, err)
					}
				}
				allowAnyHost := !webui.IsLoopbackAddr(*webAddr)
				webServer = webui.New(channelPlayer, radioStore, webui.WithAllowAnyHost(allowAnyHost))
				httpServer = &http.Server{
					Addr:              *webAddr,
					Handler:           webServer,
					ReadHeaderTimeout: 5 * time.Second,
				}
				go func() {
					log.Printf("Web UI listening on http://%s\n", *webAddr)
					if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
						log.Println("Web UI server error:", err)
					}
				}()
			}
		},
		TextMessage: func(e *gumble.TextMessageEvent) {
			if e.Sender == nil {
				return
			}

			isPrivate := len(e.TextMessage.Channels) == 0 // If no channels, is private message
			logMessage(e, isPrivate)

			strippedMessage := helper.StripHTMLTags(e.Message)
			if commands.IsCommand(strippedMessage, isPrivate, username, bConfig) {
				go func() {
					commands.CommandDispatch(channelPlayer, strippedMessage, isPrivate, e.Sender.Name)
				}()
			}
		},
		ChannelChange: func(e *gumble.ChannelChangeEvent) {
			if bConfig != nil && !e.Channel.IsRoot() {
				bConfig.Channel = e.Channel.Name
			}
			if channelPlayer != nil {
				channelPlayer.TargetUsers()
			}
		},
		Disconnect: func(e *gumble.DisconnectEvent) {
			log.Println("Disconnecting: ", e.Type)
			cleanUp()
		},
	})
}

func logMessage(e *gumble.TextMessageEvent, isPrivate bool) {
	if isPrivate {
		log.Printf("DMSG (%s): %s", e.Sender.Name, e.Message)
	} else {
		log.Printf("CMSG (%s) %s: %s", e.Sender.Channel.Name, e.Sender.Name, e.Message)
	}
}

func getValueFromFlag(lookup *flag.Flag) string {
	if lookup == nil {
		panic("getValueFromFlag: flagNotFound: nil")
	}

	return lookup.Value.String()
}

package playback

import (
	"errors"
	"os"
	"time"

	"github.com/iotku/mumzic/playlist"
	"github.com/iotku/mumzic/youtubedl"
	"layeh.com/gumble/gumble"
	"layeh.com/gumble/gumbleffmpeg"
	_ "layeh.com/gumble/opus"
)

// stream is the audio of a single track, which can be played once.
type stream interface {
	Play() error
	Stop() error            // returns once playback has ended
	Wait()                  // returns once playback has ended, for whatever reason
	Elapsed() time.Duration // how much was played
	SetVolume(volume float32)
}

type ffmpegStream struct {
	*gumbleffmpeg.Stream
}

func (s ffmpegStream) SetVolume(volume float32) {
	s.Volume = volume
}

func newFfmpegStream(client *gumble.Client, track playlist.Track) (stream, error) {
	if youtubedl.IsURL(track.Path) {
		// The whitelist may have changed since it was added
		if !youtubedl.IsWhiteListedURL(track.Path) {
			return nil, errors.New("URL doesn't meet whitelist")
		}
		return ffmpegStream{gumbleffmpeg.New(client, youtubedl.GetYtDLSource(track.Path))}, nil
	}

	if info, err := os.Stat(track.Path); err != nil || info.IsDir() {
		return nil, errors.New("file not found")
	}
	return ffmpegStream{gumbleffmpeg.New(client, gumbleffmpeg.SourceFile(track.Path))}, nil
}

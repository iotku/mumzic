package commands

import (
	"testing"
	"time"
)

func TestParseCommand(t *testing.T) {
	tests := []struct {
		msg, name    string
		isPrivate    bool
		command, arg string
	}{
		{"MusicButt command argument", "MusicButt", false, "command", "argument"},
		{"MusicButt command", "MusicButt", false, "command", ""},
		{"MusicButt: command", "MusicButt", false, "command", ""},
		{"MusicButt   command  a   b", "MusicButt", false, "command", "a b"},
		{"MusicButt", "MusicButt", false, "", ""},
		{"Music Butt command argument", "Music Butt", false, "command", "argument"},
		{"Both play fine", "Bot", false, "", ""},
		{"!command argument", "MusicButt", false, "command", "argument"},
		{" ! COMMAND Argument ", "MusicButt", false, "command", "Argument"},
		{"!", "MusicButt", false, "", ""},
		{"", "MusicButt", false, "", ""},
		{"command argument", "MusicButt", false, "", ""},
		{"command argument", "MusicButt", true, "command", "argument"},
		{"!command", "MusicButt", true, "command", ""},
		{"", "MusicButt", true, "", ""},
	}
	for _, tt := range tests {
		command, arg := parseCommand(tt.msg, tt.name, "!", tt.isPrivate)
		if command != tt.command || arg != tt.arg {
			t.Errorf("%q (private: %v): got %q %q, want %q %q", tt.msg, tt.isPrivate, command, arg, tt.command, tt.arg)
		}
	}
}

func TestLookupCommands(t *testing.T) {
	for command, expected := range map[string]bool{"play": true, "playnow": true, "rand": true, "stop": false, "skip": false} {
		req := request{command: command, arg: "x"}
		if got := req.lookup() != nil; got != expected {
			t.Errorf("%s: got %v", command, got)
		}
	}
	if (&request{command: "play"}).lookup() != nil {
		t.Error("play without an argument must not wait for lookups")
	}
}

func TestWorkerSurvivesPanic(t *testing.T) {
	jobs := make(chan func())
	defer close(jobs)
	go work(jobs)
	jobs <- func() { panic("test") }
	done := make(chan struct{})
	jobs <- func() { close(done) }
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("worker stopped")
	}
}

func TestVolumePercent(t *testing.T) {
	if got := volumePercent(0.3); got != 30 {
		t.Errorf("default volume: got %d", got)
	}
	for i := 1; i <= 100; i++ {
		if got := volumePercent(0.01 * float32(i)); got != i {
			t.Errorf("got %d, want %d", got, i)
		}
	}
}

func TestTooManySkipped(t *testing.T) {
	if got := tooManySkipped(3); got != "Only 3 tracks left, so I skipped just one." {
		t.Errorf("got %q", got)
	}
}

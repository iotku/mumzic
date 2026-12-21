package commands

import (
	"testing"

	"github.com/iotku/mumzic/database"
)

var Config database.Config

func init() {
	Config = *database.NewConfig("") // TODO: cleanup created database on disk
}

func TestGetCommandAndArg(t *testing.T) {
	// message with nickname as prefix
	got1, got2 := getCommandAndArg("MusicButt command argument", "MusicButt", &Config)
	if got1 != "command" || got2 != "argument" {
		t.Errorf("got %q %q  wanted %q %q", got1, got2, "command", "argument")
	}

	got1, got2 = getCommandAndArg("MusicButt command", "MusicButt", &Config)
	if got1 != "command" || got2 != "" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "command", "")
	}

	got1, got2 = getCommandAndArg("MusicButt", "MusicButt", &Config)
	if got1 != "" || got2 != "" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "", "")
	}

	got1, got2 = getCommandAndArg("!command argument", "MusicButt", &Config)
	if got1 != "command" || got2 != "argument" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "command", "argument")
	}
	got1, got2 = getCommandAndArg("!command", "MusicButt", &Config)
	if got1 != "command" || got2 != "" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "command", "")
	}

	got1, got2 = getCommandAndArg("!", "MusicButt", &Config)
	if got1 != "" || got2 != "" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "", "")
	}

	got1, got2 = getCommandAndArg("command argument", "MusicButt", &Config)
	if got1 != "command" || got2 != "argument" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "command", "argument")
	}

	got1, got2 = getCommandAndArg("command", "MusicButt", &Config)
	if got1 != "command" || got2 != "" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "command", "")
	}

	got1, got2 = getCommandAndArg("", "MusicButt", &Config)
	if got1 != "" || got2 != "" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "", "")
	}
}

func TestPlayNowAlias(t *testing.T) {
	// Test that "p" command is properly parsed as "playnow"
	got1, got2 := getCommandAndArg("!p song name", "MusicButt", &Config)
	if got1 != "p" || got2 != "song name" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "p", "song name")
	}

	got1, got2 = getCommandAndArg("MusicButt p song name", "MusicButt", &Config)
	if got1 != "p" || got2 != "song name" {
		t.Errorf("got %q %q, wanted %q %q", got1, got2, "p", "song name")
	}
}

func TestParseIndexSelection(t *testing.T) {
	cases := []struct {
		in     string
		want   []int
		isSpec bool
		err    bool
	}{
		{"1,2,3", []int{1, 2, 3}, true, false},
		{"1-3", []int{1, 2, 3}, true, false},
		{"1, 4, 6", []int{1, 4, 6}, true, false},
		{"2 - 3, 5", []int{2, 3, 5}, true, false},
		{"42", []int{42}, true, false},
		{"1-4", nil, true, true},
		{"1,2,3,4", nil, true, true},
		{"3-1", nil, true, true},
		{"1-999999", nil, true, true},
		{"Blink-182 - Song", nil, false, false},
		{"Tyler, The Creator", nil, false, false},
		{"0", nil, false, false},
	}
	for _, c := range cases {
		got, isSpec, err := parseIndexSelection(c.in, DefaultMaxChatAdd)
		if isSpec != c.isSpec || (err != nil) != c.err {
			t.Errorf("parseIndexSelection(%q) = (%v, %v, %v), want isSpec=%v err=%v", c.in, got, isSpec, err, c.isSpec, c.err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("parseIndexSelection(%q) = %v, want %v", c.in, got, c.want)
			continue
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Errorf("parseIndexSelection(%q)[%d] = %d, want %d", c.in, i, got[i], c.want[i])
			}
		}
	}
}

func TestSplitURLAndSelection(t *testing.T) {
	u, idx, hasSel, err := splitURLAndSelection("https://www.youtube.com/playlist?list=PL123 1, 3-4", DefaultMaxChatAdd)
	if err != nil || !hasSel || u != "https://www.youtube.com/playlist?list=PL123" || len(idx) != 3 {
		t.Fatalf("got (%q, %v, %v, %v)", u, idx, hasSel, err)
	}
	_, _, hasSel, err = splitURLAndSelection("https://www.youtube.com/playlist?list=PL123 1-5", DefaultMaxChatAdd)
	if !hasSel || err == nil {
		t.Fatalf("expected max-tracks error, got hasSel=%v err=%v", hasSel, err)
	}
	_, _, hasSel, err = splitURLAndSelection("https://www.youtube.com/watch?v=abc", DefaultMaxChatAdd)
	if hasSel || err != nil {
		t.Fatalf("expected no selection, got hasSel=%v err=%v", hasSel, err)
	}
}

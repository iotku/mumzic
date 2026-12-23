package main

import (
	"testing"

	"layeh.com/gumble/gumble"
)

func TestIsPrivate(t *testing.T) {
	channels := []*gumble.Channel{{}}
	tests := []struct {
		message  gumble.TextMessage
		expected bool
	}{
		{gumble.TextMessage{Users: []*gumble.User{{}}}, true},
		{gumble.TextMessage{Channels: channels}, false},
		{gumble.TextMessage{Trees: channels}, false},
	}
	for _, tt := range tests {
		if got := isPrivate(&gumble.TextMessageEvent{TextMessage: tt.message}); got != tt.expected {
			t.Errorf("%+v: got %v", tt.message, got)
		}
	}
}

func TestPlainText(t *testing.T) {
	for message, expected := range map[string]string{
		"!find Simon &amp; Garfunkel": "!find Simon & Garfunkel",
		`!play <a href="https://youtu.be/x?a=1&amp;b=2">https://youtu.be/x?a=1&amp;b=2</a>`: "!play https://youtu.be/x?a=1&b=2",
		"!find &lt;3": "!find <3",
	} {
		if got := plainText(message); got != expected {
			t.Errorf("%q: got %q, want %q", message, got, expected)
		}
	}
}

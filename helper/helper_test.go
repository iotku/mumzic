package helper

import (
	"testing"
	"time"

	"layeh.com/gumble/gumble"
)

// A reply to a user who has left must be dropped without ending the worker, which would block every later send.
func TestWorkerSurvivesDepartedUser(t *testing.T) {
	client := &gumble.Client{Users: gumble.Users{}, Self: &gumble.User{Name: "bot"}}
	messages := make(chan msgBundle)
	handled := make(chan msgKind, 2)
	go watchMsgChan(messages, func(bundle msgBundle) {
		sendBundle(bundle)
		handled <- bundle.kind
	})
	defer close(messages)

	for _, kind := range []msgKind{kindUser, kindChannel} {
		messages <- msgBundle{client: client, kind: kind, username: "gone", msg: "hi"}
		select {
		case <-handled:
		case <-time.After(5 * time.Second):
			t.Fatal("message worker stopped")
		}
	}
}

func TestStripHTMLTags(t *testing.T) {
	if got := StripHTMLTags(`!play <a href="https://youtu.be/x">https://youtu.be/x</a>`); got != "!play https://youtu.be/x" {
		t.Errorf("got %q", got)
	}
}

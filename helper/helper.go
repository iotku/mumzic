package helper

import (
	"log"
	"regexp"
	"time"

	"layeh.com/gumble/gumble"
	"layeh.com/gumble/gumble/MumbleProto"
)

type msgKind int

const (
	kindChannel msgKind = iota
	kindUser
	kindComment
)

type msgBundle struct {
	client   *gumble.Client
	kind     msgKind
	username string // recipient, only for kindUser
	msg      string
}

// Mumble servers generally have rate limiting which should be accounted for, messages sent too fast will be dropped!
// Murmur default: Burst = 5, MessageLimit (after burst) 1/sec
const (
	burstLimit   = 5
	burstReset   = 6 * time.Second
	waitDuration = 1*time.Second + 120*time.Millisecond // How long to wait when throttling
	queueSize    = 64
)

var msgChan = make(chan msgBundle, queueSize)

var htmlTags = regexp.MustCompile("<[^>]*>")

func init() {
	go watchMsgChan(msgChan, sendBundle)
}

// watchMsgChan waits on messages for incoming messages and rate limits the output in an attempt to avoid rate limits.
// It is the only reader, so it must keep going no matter what happens to a single message.
func watchMsgChan(messages <-chan msgBundle, send func(msgBundle)) {
	var burstCount uint
	lastSent := time.Now()
	for bundle := range messages {
		// Buffering logic to avoid messages being dropped by sending too fast
		// TODO: Should the cooldown for private messages remain the same as for main channel messages?
		if time.Since(lastSent) > burstReset {
			burstCount = 0
		}
		burstCount++

		if burstCount >= burstLimit {
			time.Sleep(waitDuration)
		}

		send(bundle)
		lastSent = time.Now()
	}
}

// sendBundle sends the message to the mumble server. Messages to users who have since left are dropped.
func sendBundle(bundle msgBundle) {
	client := bundle.client
	message := gumble.TextMessage{Message: bundle.msg}

	switch bundle.kind {
	case kindComment:
		// Self.SetComment would panic if we've just been kicked
		packet := MumbleProto.UserState{Session: &client.Self.Session, Comment: &bundle.msg}
		LogErr(client.Conn.WriteProto(&packet), "Set comment")
		return
	case kindChannel:
		// Client state may only be read inside of Do, as gumble modifies it when users join/leave/move.
		client.Do(func() {
			if client.Self.Channel != nil {
				message.Channels = []*gumble.Channel{client.Self.Channel}
			}
		})
	case kindUser:
		if user := FindUser(client, bundle.username); user != nil {
			message.Users = []*gumble.User{user}
		}
	}

	if message.Channels == nil && message.Users == nil {
		log.Println("Dropping message, recipient is gone:", bundle.username)
		return
	}
	client.Send(&message)
}

// FindUser safely looks up a connected user by name, returns nil if there is no such user.
func FindUser(client *gumble.Client, username string) (user *gumble.User) {
	client.Do(func() {
		user = client.Users.Find(username)
	})
	return user
}

// ChannelPath returns the names of the channels leading from (but excluding) the root to the one the bot is in.
func ChannelPath(client *gumble.Client) (path []string) {
	client.Do(func() {
		for channel := client.Self.Channel; channel != nil && !channel.IsRoot(); channel = channel.Parent {
			path = append([]string{channel.Name}, path...)
		}
	})
	return path
}

// Move asks the server to move the bot to channel, which takes effect later on.
func Move(client *gumble.Client, channel *gumble.Channel) {
	packet := MumbleProto.UserState{Session: &client.Self.Session, ChannelId: &channel.ID}
	LogErr(client.Conn.WriteProto(&packet), "Move")
}

// StripHTMLTags removes all html tags from string in order to be parsed easier
func StripHTMLTags(str string) string {
	return htmlTags.ReplaceAllString(str, "")
}

// enqueue never blocks, so it may be used while holding locks. A full queue is already over a minute behind.
func enqueue(bundle msgBundle) {
	select {
	case msgChan <- bundle:
	default:
		log.Println("[error] too many outgoing messages, dropping one")
	}
}

// ChanMsg sends supplied to the current mumble channel the bot is occupying
func ChanMsg(client *gumble.Client, msg string) {
	enqueue(msgBundle{client: client, kind: kindChannel, msg: msg})
}

// UserMsg sends msg directly to user by username supplied
func UserMsg(client *gumble.Client, username string, msg string) {
	enqueue(msgBundle{client: client, kind: kindUser, username: username, msg: msg})
}

// SetComment sets the comment for itself
func SetComment(client *gumble.Client, comment string) {
	enqueue(msgBundle{client: client, kind: kindComment, msg: comment})
}

// MsgDispatch will send to either UserMsg or ChanMsg depending on if message is private or not.
// For messages that will reply in PM (such as !list) if sent directly to bot
func MsgDispatch(client *gumble.Client, isPrivate bool, username string, msg string) {
	if isPrivate {
		UserMsg(client, username, msg)
	} else {
		ChanMsg(client, msg)
	}
}

func DebugPrintln(inter ...interface{}) {
	if inter != nil {
		log.Println(inter...)
	}
}

func LogErr(err error, why string) {
	if err != nil {
		log.Println("[error] " + why + ": " + err.Error())
	}
}

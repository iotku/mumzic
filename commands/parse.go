package commands

import "strings"

// parseCommand splits a message into a lowercase command and its argument. Outside of private messages it must begin
// with either the prefix or name of the bot, otherwise the command is empty.
func parseCommand(msg, name, prefix string, isPrivate bool) (command, arg string) {
	msg = strings.TrimSpace(msg)
	if rest, ok := cutName(msg, name); ok {
		msg = rest
	} else if rest, ok := strings.CutPrefix(msg, prefix); ok {
		msg = rest
	} else if !isPrivate {
		return "", ""
	}

	fields := strings.Fields(msg)
	if len(fields) == 0 {
		return "", ""
	}
	return strings.ToLower(fields[0]), strings.Join(fields[1:], " ")
}

// cutName removes name from the beginning of msg, unless it's merely the beginning of another word.
func cutName(msg, name string) (rest string, ok bool) {
	rest, ok = strings.CutPrefix(msg, name)
	if !ok || name == "" {
		return msg, false
	}
	if rest != "" && !strings.ContainsAny(rest[:1], " \t\n:,") {
		return msg, false
	}
	return strings.TrimLeft(rest, ":,"), true
}

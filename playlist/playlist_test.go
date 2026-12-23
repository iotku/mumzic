package playlist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tracks(names string) (result []Track) {
	for _, name := range strings.Fields(names) {
		result = append(result, Track{Path: name, Human: name})
	}
	return
}

func expect(t *testing.T, list *List, want string) {
	t.Helper()
	var got []string
	for _, track := range list.Remaining() {
		got = append(got, track.Path)
	}
	if strings.Join(got, " ") != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSkip(t *testing.T) {
	tests := []struct {
		amount, skipped int
		left            string
	}{
		{-1, 0, "a b c d"},
		{0, 0, "a b c d"},
		{1, 1, "b c d"},
		{3, 3, "d"},
		{4, 1, "b c d"},
		{999, 1, "b c d"},
	}
	for _, tt := range tests {
		var list List
		list.Add(tracks("a b c d")...)
		if got := list.Skip(tt.amount); got != tt.skipped {
			t.Errorf("Skip(%d) = %d, want %d", tt.amount, got, tt.skipped)
		}
		expect(t, &list, tt.left)
	}

	var list List
	if list.Skip(1) != 0 {
		t.Error("skipped in an empty list")
	}
	list.Add(tracks("a")...)
	if list.Skip(1) != 0 {
		t.Error("skipped past the last track")
	}
}

func TestInsertion(t *testing.T) {
	var list List
	list.AddNext(tracks("a")[0])
	list.Add(tracks("c")...)
	list.AddNext(tracks("b")[0])
	expect(t, &list, "a b c")

	list.Interrupt(tracks("x")[0]) // a is still pending
	expect(t, &list, "x a b c")
	list.MarkStarted()
	list.Interrupt(tracks("y")[0]) // x isn't
	expect(t, &list, "y a b c")

	list.MarkFinished()
	expect(t, &list, "a b c")
	if current, _ := list.Current(); current.Path != "y" {
		t.Errorf("finished track was dropped, current is %q", current.Path)
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	var list List
	if err := list.Load(dir, "host"); err != nil {
		t.Errorf("no playlist: %v", err)
	}

	list.Add(tracks("a b")...)
	list.MarkFinished()
	if err := list.Save(dir, "host"); err != nil {
		t.Fatal(err)
	}
	var loaded List
	if err := loaded.Load(dir, "host"); err != nil {
		t.Fatal(err)
	}
	expect(t, &loaded, "b")
	if !loaded.IsPending() {
		t.Error("restored track isn't pending")
	}

	// Finishing the playlist must not bring back the old one
	loaded.MarkFinished()
	if err := loaded.Save(dir, "host"); err != nil {
		t.Fatal(err)
	}
	var empty List
	if err := empty.Load(dir, "host"); err != nil {
		t.Fatal(err)
	}
	expect(t, &empty, "")
}

func TestLoadInvalid(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, directory), 0700); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"", `[["a","b"`, `[["a"]]`} {
		if err := os.WriteFile(filepath.Join(dir, directory, "host"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		var list List
		if err := list.Load(dir, "host"); err == nil {
			t.Errorf("%q was accepted", content)
		}
		expect(t, &list, "")
	}
}

func TestResolveRejects(t *testing.T) {
	// None of these may reach yt-dlp
	t.Setenv("PATH", "")
	for arg, want := range map[string]string{
		"":                   "no ID",
		"https://evil.com/":  "whitelist",
		"HTTP://127.0.0.1/x": "whitelist",
		"//127.0.0.1/x":      "whitelist",
		"file:///etc/passwd": "whitelist",
		"99999":              "ID 99999 not found",
		"-1":                 "ID -1 not found",
	} {
		if _, err := Resolve(arg); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Resolve(%q): got %v, want %q", arg, err, want)
		}
	}
}

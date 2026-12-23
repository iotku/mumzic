package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func open(t *testing.T, dir string) {
	t.Helper()
	if err := Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		Close()
		ConfigDB, MediaDB = nil, nil
	})
}

func TestConfigRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	open(t, dir)
	config, err := LoadConfig("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if config.Prefix != "!" || config.MaxLines != 5 || config.SongDB != DefaultMediaDBPath {
		t.Errorf("unexpected defaults %+v", config)
	}
	if _, ok := config.ChannelPath(); ok {
		t.Error("new config has a channel")
	}

	config.Volume = 0.5
	config.SetChannelPath([]string{"Music", `Jazz "&" Blues`})
	if err := config.Save(); err != nil {
		t.Fatal(err)
	}
	Close()

	open(t, dir)
	loaded, err := LoadConfig("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(config, loaded) {
		t.Errorf("got %+v, want %+v", loaded, config)
	}
}

func TestChannelPath(t *testing.T) {
	config := Config{Channel: "Lobby"} // saved by an older version
	if path, ok := config.ChannelPath(); !ok || !reflect.DeepEqual(path, []string{"Lobby"}) {
		t.Errorf("got %q, %v", path, ok)
	}
	config.SetChannelPath(nil)
	if path, ok := config.ChannelPath(); !ok || len(path) != 0 {
		t.Errorf("root: got %q, %v", path, ok)
	}
}

// Bind mounting config.db for Docker requires creating an empty file first
func TestOpenEmptyFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.db"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	open(t, dir)
	if _, err := LoadConfig("example.com"); err != nil {
		t.Error(err)
	}
}

func TestOpenMigratesOldSchema(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(dir, "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE config (Hostname TEXT NOT NULL, VolumeLevel REAL NOT NULL, LastChannel TEXT NOT NULL,
		CmdPrefix TEXT NOT NULL, SongDB TEXT NOT NULL);
		INSERT INTO config VALUES ('example.com', 0.5, 'Lobby', '?', './media.db')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	open(t, dir)
	config, err := LoadConfig("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if config.MaxLines != 5 || config.Prefix != "?" {
		t.Errorf("got %+v", config)
	}
}

func TestOpenMediaUnusable(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.db")
	garbage := filepath.Join(dir, "garbage.db")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(garbage, []byte("certainly not a sqlite database"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{filepath.Join(dir, "missing.db"), empty, garbage, dir} {
		OpenMedia(path)
		if MediaDB != nil {
			t.Errorf("%s was opened", path)
			MediaDB = nil
		}
	}
}

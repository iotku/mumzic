package search

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iotku/mumzic/database"
)

func openMedia(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "media.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE music (artist TEXT NOT NULL, album TEXT NOT NULL, title TEXT NOT NULL, path TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	database.MediaDB = db
	t.Cleanup(func() {
		database.MediaDB = nil
		_ = db.Close()
	})
}

func add(t *testing.T, artist, title string) {
	t.Helper()
	if _, err := database.MediaDB.Exec("INSERT INTO music VALUES (?, 'Album', ?, '/music/' || ?)", artist, title, title); err != nil {
		t.Fatal(err)
	}
}

func TestNoLocalTracks(t *testing.T) {
	check := func(name string) {
		if ids, err := GetRandomTrackIDs(1); len(ids) != 0 || err != nil {
			t.Errorf("%s: random got %v, %v", name, ids, err)
		}
		if _, path, err := GetTrackById(1); path != "" || err != nil {
			t.Errorf("%s: by ID got %q, %v", name, path, err)
		}
		if results, _, err := FindArtistTitle("a"); len(results) != 0 || err != nil {
			t.Errorf("%s: find got %v, %v", name, results, err)
		}
	}
	check("missing database")
	openMedia(t)
	check("empty database")
}

func TestFindArtistTitle(t *testing.T) {
	openMedia(t)
	add(t, "Simon & Garfunkel", "100% Pure")
	add(t, "Other", "100 Bottles Pure")

	for query, expected := range map[string]int{"100% pure": 1, "simon & garfunkel 100": 1, "pure": 2, "_": 0, `\`: 0} {
		if results, hasMore, err := FindArtistTitle(query); len(results) != expected || hasMore || err != nil {
			t.Errorf("%q: got %q, %v, %v", query, results, hasMore, err)
		}
	}

	for i := 0; i < MaxResults; i++ {
		add(t, "Many", fmt.Sprintf("Song %d", i))
	}
	if results, hasMore, _ := FindArtistTitle("many"); len(results) != MaxResults || hasMore {
		t.Errorf("exactly the limit: got %d, %v", len(results), hasMore)
	}
	add(t, "Many", "One more")
	if results, hasMore, _ := FindArtistTitle("many"); len(results) != MaxResults || !hasMore {
		t.Errorf("over the limit: got %d, %v", len(results), hasMore)
	}
}

func TestErrorsAreReturned(t *testing.T) {
	openMedia(t)
	if _, err := database.MediaDB.Exec("DROP TABLE music"); err != nil {
		t.Fatal(err)
	}
	_, randErr := GetRandomTrackIDs(1)
	_, _, idErr := GetTrackById(1)
	_, _, findErr := FindArtistTitle("a")
	for _, err := range []error{randErr, idErr, findErr} {
		if err == nil || !strings.Contains(err.Error(), "music") {
			t.Errorf("got %v", err)
		}
	}
}

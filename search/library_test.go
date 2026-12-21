package search

import (
	"database/sql"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE music (artist TEXT NOT NULL, album TEXT NOT NULL, title TEXT NOT NULL, path TEXT NOT NULL);
	INSERT INTO music VALUES
	 ('Lemon Demon','Spirit Phone','Reaganomics','/m/Lemon Demon/Spirit Phone/12 Reaganomics.flac'),
	 ('Lemon Demon','Spirit Phone','Lifetime Achievement Award','/m/Lemon Demon/Spirit Phone/01 Lifetime.flac'),
	 ('Guest','Spirit Phone','Bonus','/m/Lemon Demon/Spirit Phone/13 Bonus.flac'),
	 ('','','','/m/Ken Ashcorp - Pippa/Pippa (Vocals).mp3'),
	 ('','','','/m/Ken Ashcorp - Pippa/Pippa (Instrumental).mp3'),
	 ('QT','Baby Bubbles','Hey QT','/m/QT/Hey QT.flac');`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestFormatTrackHuman(t *testing.T) {
	cases := [][4]string{
		{"A", "T", "/x.flac", "A - T"},
		{"", "T", "/x.flac", "T"},
		{"", "", "/dir/Some File.mp3", "Some File"},
	}
	for _, c := range cases {
		if got := FormatTrackHuman(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("FormatTrackHuman(%q,%q,%q)=%q want %q", c[0], c[1], c[2], got, c[3])
		}
	}
}

func TestListAlbums(t *testing.T) {
	db := testDB(t)
	albums, err := listAlbums(db, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(albums) != 3 {
		t.Fatalf("expected 3 albums, got %+v", albums)
	}
	// sorted by name: Baby Bubbles, Ken Ashcorp - Pippa (folder), Spirit Phone
	if albums[0].Name != "Baby Bubbles" || albums[1].Name != "Ken Ashcorp - Pippa" || albums[2].Name != "Spirit Phone" {
		t.Fatalf("unexpected order %+v", albums)
	}
	if !albums[1].IsFolder || albums[1].TrackCount != 2 || albums[1].Key != "folder:/m/Ken Ashcorp - Pippa" {
		t.Fatalf("folder fallback wrong: %+v", albums[1])
	}
	if albums[2].TrackCount != 3 || albums[2].Artist != variousArtists {
		t.Fatalf("album grouping wrong: %+v", albums[2])
	}

	filtered, _ := listAlbums(db, "lemon") // matches a track artist even though album artist is "Various Artists"
	if len(filtered) != 1 || filtered[0].Name != "Spirit Phone" {
		t.Fatalf("expected match on track artist, got %+v", filtered)
	}
	filtered, _ = listAlbums(db, "spirit")
	if len(filtered) != 1 {
		t.Fatalf("expected 1 match, got %+v", filtered)
	}
}

func TestGetAlbumTracks(t *testing.T) {
	db := testDB(t)
	tracks, err := getAlbumTracks(db, "album:Spirit Phone")
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 3 || tracks[0].Title != "Lifetime Achievement Award" || tracks[2].Title != "Bonus" {
		t.Fatalf("unexpected tracks %+v", tracks)
	}
	folder, _ := getAlbumTracks(db, "folder:/m/Ken Ashcorp - Pippa")
	if len(folder) != 2 || folder[0].Human != "Pippa (Instrumental)" {
		t.Fatalf("unexpected folder tracks %+v", folder)
	}
}

func TestSearchTracks(t *testing.T) {
	db := testDB(t)
	res, err := searchTracks(db, "pippa", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 results, got %+v", res)
	}
	none, _ := searchTracks(nil, "x", 10)
	if none != nil {
		t.Fatal("nil db should return nil")
	}
}

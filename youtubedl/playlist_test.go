package youtubedl

import (
	"context"
	"testing"
)

func TestParseFlatPlaylistJSON(t *testing.T) {
	data := []byte(`{"_type": "url", "ie_key": "Youtube", "id": "aaa", "url": "https://www.youtube.com/watch?v=aaa", "title": "First", "duration": 61.0}
{"_type": "url", "ie_key": "Youtube", "id": "bbb", "url": "bbb", "title": "Bare ID"}
{"_type": "url", "ie_key": "Youtube", "id": "ccc", "url": "https://www.youtube.com/watch?v=ccc", "title": "[Deleted video]"}
{"_type": "url", "ie_key": "Youtube", "id": "ddd", "url": "https://www.youtube.com/watch?v=ddd", "title": "[Private video]"}

{"_type": "url", "ie_key": "Soundcloud", "id": "123", "url": "https://soundcloud.com/artist/track", "title": ""}
{"id": "eee", "title": "Single Video", "webpage_url": "https://www.youtube.com/watch?v=eee", "url": "https://rr1.googlevideo.com/xyz", "extractor_key": "Youtube", "duration": 200}
{"_type": "url", "ie_key": "Generic", "id": "zzz", "url": "zzz", "title": "Unresolvable"}
`)
	got, err := parseFlatPlaylistJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []PlaylistEntry{
		{URL: "https://www.youtube.com/watch?v=aaa", Title: "First", Duration: 61},
		{URL: "https://www.youtube.com/watch?v=bbb", Title: "Bare ID"},
		{URL: "https://soundcloud.com/artist/track", Title: "https://soundcloud.com/artist/track"},
		{URL: "https://www.youtube.com/watch?v=eee", Title: "Single Video", Duration: 200},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestParseFlatPlaylistJSONInvalid(t *testing.T) {
	if _, err := parseFlatPlaylistJSON([]byte("not json")); err == nil {
		t.Fatal("expected error")
	}
}

func TestResolveYtDLRejectsNonWhitelisted(t *testing.T) {
	AllowedURLPrefixes = []string{"https://www.youtube.com/"}
	if _, err := ResolveYtDL(context.Background(), "https://evil.example/playlist", 5); err == nil {
		t.Fatal("expected whitelist error")
	}
	if _, err := ResolveYtDL(context.Background(), "   ", 5); err == nil {
		t.Fatal("expected empty input error")
	}
	AllowedURLPrefixes = []string{"https://soundcloud.com/"}
	if _, err := ResolveYtDL(context.Background(), "some search", 5); err == nil {
		t.Fatal("expected search to be rejected when youtube not whitelisted")
	}
}

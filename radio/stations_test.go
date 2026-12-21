package radio

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreateDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "radios.json")
	s, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.List()) != len(DefaultStations) {
		t.Fatalf("expected defaults, got %d", len(s.List()))
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("defaults were not written:", err)
	}
	if _, ok := s.Get("somafm-groove-salad"); !ok {
		t.Fatal("expected default station")
	}
}

func TestAddRemovePersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "radios.json")
	s, _ := LoadOrCreate(path)

	st, err := s.Add(Station{Name: "  My Station!  ", URL: "https://example.com/stream.mp3", Genre: "Jazz"})
	if err != nil {
		t.Fatal(err)
	}
	if st.ID != "my-station" || st.Name != "My Station!" {
		t.Fatalf("unexpected station %+v", st)
	}
	dup, err := s.Add(Station{Name: "My Station", URL: "http://example.com/2"})
	if err != nil || dup.ID != "my-station-2" {
		t.Fatalf("duplicate id handling failed: %+v %v", dup, err)
	}

	reloaded, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.List()) != len(DefaultStations)+2 {
		t.Fatalf("expected persisted stations, got %d", len(reloaded.List()))
	}

	if err := reloaded.Remove("my-station"); err != nil {
		t.Fatal(err)
	}
	if err := reloaded.Remove("my-station"); err == nil {
		t.Fatal("expected not found error")
	}
	again, _ := LoadOrCreate(path)
	if _, ok := again.Get("my-station"); ok {
		t.Fatal("removed station persisted")
	}
}

func TestAddValidation(t *testing.T) {
	s, _ := LoadOrCreate(filepath.Join(t.TempDir(), "radios.json"))
	bad := []Station{
		{Name: "", URL: "https://example.com"},
		{Name: "x", URL: "file:///etc/passwd"},
		{Name: "x", URL: "/local/file.mp3"},
		{Name: "x", URL: "https://"},
	}
	for _, b := range bad {
		if _, err := s.Add(b); err == nil {
			t.Errorf("expected validation error for %+v", b)
		}
	}
}

func TestInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "radios.json")
	os.WriteFile(path, []byte("{nope"), 0600)
	if _, err := LoadOrCreate(path); err == nil {
		t.Fatal("expected error for invalid file")
	}
}

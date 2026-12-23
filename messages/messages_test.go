package messages

import (
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestMoreAndLess(t *testing.T) {
	rows := strings.Split("abcdefghijkl", "")
	if extra := SaveMoreRows("user", 5, rows, MakeTable("")); extra != 7 {
		t.Errorf("got %d extra rows", extra)
	}

	steps := []struct {
		get  func(string, int) []string
		want []string
	}{
		{GetLess, []string{"Nothing less"}},
		{GetMore, []string{"5: f", "6: g", "7: h", "8: i", "9: j"}},
		{GetMore, []string{"10: k", "11: l"}},
		{GetMore, []string{"Nothing more"}},
		{GetLess, []string{"5: f", "6: g", "7: h", "8: i", "9: j"}},
		{GetLess, []string{"0: a", "1: b", "2: c", "3: d", "4: e"}},
		{GetLess, []string{"Nothing less"}},
	}
	for i, step := range steps {
		if got := step.get("user", 5); !reflect.DeepEqual(got, step.want) {
			t.Errorf("step %d: got %q, want %q", i, got, step.want)
		}
	}

	SaveMoreRows("user", 5, rows[:3], MakeTable(""))
	if got := GetMore("user", 5); got[0] != "Nothing more" {
		t.Errorf("single page: got %q", got)
	}
	if got := GetMore("stranger", 5); got[0] != "Nothing more" {
		t.Errorf("no results: got %q", got)
	}
}

func TestPagersConcurrently(t *testing.T) {
	var wg sync.WaitGroup
	for _, sender := range []string{"a", "b", "c", "d"} {
		wg.Add(1)
		go func(sender string) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				SaveMoreRows(sender, 1, []string{"1", "2", "3"}, MakeTable(""))
				GetMore(sender, 1)
				GetLess(sender, 1)
			}
		}(sender)
	}
	wg.Wait()
}

func TestFindCoverArtPath(t *testing.T) {
	dir := t.TempDir()
	song := filepath.Join(dir, "song.mp3")
	if got := FindCoverArtPath(song); got != "" {
		t.Errorf("empty directory: got %q", got)
	}
	for _, name := range []string{"back.png", "cover.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := FindCoverArtPath(song); filepath.Base(got) != "back.png" {
		t.Errorf("any image: got %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "Cover.JPG"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := FindCoverArtPath(song); filepath.Base(got) != "Cover.JPG" {
		t.Errorf("cover: got %q", got)
	}
}

func TestGenerateCoverArtImgExtremeRatio(t *testing.T) {
	if got := GenerateCoverArtImg(image.NewGray(image.Rect(0, 0, 60000, 1)), 5000); got == "" {
		t.Error("no image generated")
	}
}

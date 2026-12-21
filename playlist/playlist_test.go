package playlist

import (
	"fmt"
	"sync"
	"testing"
)

func entries(names ...string) []Entry {
	out := make([]Entry, 0, len(names))
	for _, n := range names {
		out = append(out, Entry{Path: "/music/" + n + ".flac", Title: n})
	}
	return out
}

func titles(l *List) []string {
	items, _, _ := l.Snapshot(0)
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Title)
	}
	return out
}

func eq(t *testing.T, got []string, want ...string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestQueueEntries(t *testing.T) {
	var l List
	l.QueueEntries(entries("a", "b"))
	l.QueueEntries([]Entry{{Path: "", Title: "skipped"}, {Path: "https://youtube.com/watch?v=x", Title: "  "}})
	eq(t, titles(&l), "a", "b", "https://youtube.com/watch?v=x")

	items, pos, total := l.Snapshot(0)
	if pos != 0 || total != 3 || !items[0].IsCurrent || items[2].Source != "ytdlp" || items[0].Source != "local" {
		t.Fatalf("unexpected snapshot %+v pos=%d total=%d", items, pos, total)
	}
}

func TestQueueEntriesNext(t *testing.T) {
	var l List
	l.QueueEntriesNext(entries("a"))
	l.QueueEntries(entries("d"))
	l.QueueEntriesNext(entries("b", "c"))
	eq(t, titles(&l), "a", "b", "c", "d")

	l.Next()
	l.QueueEntriesNext(entries("x"))
	eq(t, titles(&l), "b", "x", "c", "d")
}

func TestRemoveAt(t *testing.T) {
	var l List
	l.QueueEntries(entries("a", "b", "c"))
	if err := l.RemoveAt(0); err == nil {
		t.Fatal("expected error removing current track")
	}
	if err := l.RemoveAt(5); err != ErrInvalidIndex {
		t.Fatalf("expected ErrInvalidIndex, got %v", err)
	}
	if err := l.RemoveAt(1); err != nil {
		t.Fatal(err)
	}
	eq(t, titles(&l), "a", "c")
}

func TestMove(t *testing.T) {
	var l List
	l.QueueEntries(entries("a", "b", "c", "d"))
	if err := l.Move(3, 1); err != nil {
		t.Fatal(err)
	}
	eq(t, titles(&l), "a", "d", "b", "c")
	if err := l.Move(1, 3); err != nil {
		t.Fatal(err)
	}
	eq(t, titles(&l), "a", "b", "c", "d")
	if err := l.Move(0, 2); err != ErrInvalidIndex {
		t.Fatal("moving the current track should fail")
	}
	if err := l.Move(1, 9); err != ErrInvalidIndex {
		t.Fatal("moving out of range should fail")
	}
}

func TestJumpAndClear(t *testing.T) {
	var l List
	l.QueueEntries(entries("a", "b", "c", "d"))
	if err := l.JumpTo(2); err != nil {
		t.Fatal(err)
	}
	if l.GetCurrentHuman() != "c" || l.Count() != 2 {
		t.Fatalf("jump failed: %s %d", l.GetCurrentHuman(), l.Count())
	}
	if err := l.JumpTo(-1); err == nil {
		t.Fatal("expected error")
	}
	l.ClearUpcoming()
	eq(t, titles(&l), "c")
	l.ClearAll()
	if !l.IsEmpty() || l.GetCurrentPath() != "" || l.GetPosition() != 0 {
		t.Fatal("ClearAll did not empty playlist")
	}
}

func TestSnapshotMax(t *testing.T) {
	var l List
	l.QueueEntries(entries("a", "b", "c"))
	items, _, total := l.Snapshot(2)
	if len(items) != 2 || total != 3 {
		t.Fatalf("got %d items total %d", len(items), total)
	}
}

func TestConcurrentAccess(t *testing.T) {
	var l List
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); l.QueueEntries(entries("a", "b")) }()
		go func() { defer wg.Done(); l.Snapshot(0); l.HasNext(); l.Count() }()
		go func() { defer wg.Done(); l.Next(); _ = l.RemoveAt(l.GetPosition() + 1) }()
	}
	wg.Wait()
}

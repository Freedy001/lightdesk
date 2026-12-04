package fswatch

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func writeEntry(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPollTracksMultipleRootsAndFiltersEntries(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	visible := filepath.Join(a, "album")
	hidden := filepath.Join(a, ".hidden")
	for _, dir := range []string{visible, hidden} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var fired []string
	w := New(Options{
		Debounce: time.Second,
		Filter: func(_ string, entry fs.DirEntry) EntryMode {
			if strings.HasPrefix(entry.Name(), ".") || strings.HasSuffix(entry.Name(), ".tmp") {
				return Skip
			}
			if entry.IsDir() {
				return PresenceOnly
			}
			return Track
		},
		OnChange: func(_ context.Context, id string) { fired = append(fired, id) },
	})
	w.SetRoots(map[string]string{"a": a, "b": b})
	now := time.Now()
	poll := func() {
		w.check(t.Context(), now, false, false)
		now = now.Add(time.Second)
	}
	poll()
	writeEntry(t, filepath.Join(hidden, "ignored.jpg"), "hidden")
	writeEntry(t, filepath.Join(visible, "ignored.tmp"), "temporary")
	poll()
	poll()
	if len(fired) != 0 {
		t.Fatalf("ignored entries triggered notifications: %v", fired)
	}

	first, second := filepath.Join(visible, "a.jpg"), filepath.Join(b, "b.jpg")
	writeEntry(t, first, "a")
	writeEntry(t, second, "b")
	poll()
	writeEntry(t, first, "longer")
	poll()
	if !slices.Equal(fired, []string{"b"}) {
		t.Fatalf("only the settled root should fire, got %v", fired)
	}
	poll()
	if !slices.Equal(fired, []string{"b", "a"}) {
		t.Fatalf("root a did not settle, got %v", fired)
	}

	stamp := time.Unix(10, 0)
	if err := os.Chtimes(first, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	poll()
	poll()
	if !slices.Equal(fired, []string{"b", "a", "a"}) {
		t.Fatalf("modification time change did not fire, got %v", fired)
	}

	w.SetRoots(map[string]string{"a": t.TempDir()})
	poll()
	poll()
	if len(fired) != 3 {
		t.Fatalf("replacing a root triggered a notification: %v", fired)
	}
}

func TestSuppressAndRefreshBaseline(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "copy")
	w := New(Options{
		Debounce: time.Second,
		OnChange: func(context.Context, string) { t.Error("unexpected change") },
	})
	w.SetRoots(map[string]string{"pair": dir})
	now := time.Now()
	poll := func() {
		w.check(t.Context(), now, false, false)
		now = now.Add(time.Second)
	}
	poll()
	w.Suppress(file, time.Minute)
	writeEntry(t, file, "new")
	poll()
	poll()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	poll()
	poll()

	writeEntry(t, filepath.Join(dir, "another"), "pending")
	poll()
	if w.nextDeadline().IsZero() {
		t.Fatal("unsuppressed write did not create a pending change")
	}
	w.RefreshBaseline("pair")
	poll()
	poll()
	if !w.nextDeadline().IsZero() {
		t.Fatal("baseline refresh left a pending change")
	}
}

func TestTimerRechecksAndTracksAvailability(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "album")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		events := make(chan string, 8)
		requireEvent := func(want string) {
			t.Helper()
			select {
			case got := <-events:
				if got != want {
					t.Fatalf("event = %q, want %q", got, want)
				}
			default:
				t.Fatalf("missing event %q", want)
			}
		}
		w := New(Options{
			PollInterval:   time.Second,
			Debounce:       200 * time.Millisecond,
			CaptureOnStart: true,
			SettleOnTimer:  true,
			OnChange:       func(context.Context, string) { events <- "change" },
			OnOffline:      func(context.Context, string) { events <- "offline" },
		})
		w.SetRoots(map[string]string{"gallery": dir})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go w.Run(ctx)
		synctest.Wait()
		file := filepath.Join(dir, "photo.jpg")
		writeEntry(t, file, "first")
		time.Sleep(1100 * time.Millisecond)
		writeEntry(t, file, "subsequent write before the timer fires")
		time.Sleep(150 * time.Millisecond)
		synctest.Wait()
		select {
		case event := <-events:
			t.Fatalf("timer failed to detect the second write: %q", event)
		default:
		}
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		requireEvent("change")
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		time.Sleep(600 * time.Millisecond)
		synctest.Wait()
		requireEvent("offline")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		requireEvent("change")
		select {
		case event := <-events:
			t.Fatalf("unexpected extra event: %q", event)
		default:
		}
	})
}

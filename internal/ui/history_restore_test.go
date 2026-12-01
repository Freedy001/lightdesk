package ui

import (
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/usersettings"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
)

func TestRestoreAndSwitchRecentSources(t *testing.T) {
	file := filepath.Join(t.TempDir(), "source-history.json")
	first, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	updates := make(chan func(), 16)
	newSession := func() *state.Browser {
		t.Helper()
		a := state.New(t.Context(), server.New(t.TempDir()))
		a.Update = func(fn func()) { updates <- fn }
		a.History, err = usersettings.ReadSourceHistory(file)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	finishScan := func(a *state.Browser) {
		t.Helper()
		if a.Task != "扫描照片" {
			t.Fatalf("no scan running: %q", a.Task)
		}
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for a.Task != "" {
			select {
			case update := <-updates:
				update()
			case <-deadline.C:
				t.Fatal("timed out waiting for directory scan")
			}
		}
		a.Jobs.Wait()
	}

	a := newSession()
	a.Scan(first)
	finishScan(a)
	a.Scan(second)
	finishScan(a)

	reopened := newSession()
	reopened.RestoreSource()
	finishScan(reopened)
	if reopened.Root != second || !slices.Equal(reopened.History.Paths, []string{second, first}) {
		t.Fatalf("restored %q with history %v", reopened.Root, reopened.History.Paths)
	}

	tt := ui.NewTester(rootView(reopened), 1100, 720)
	openMenu := func() {
		t.Helper()
		button, ok := tt.AccessByRole(ui.RoleMenuButton, "选择照片来源")
		if !ok {
			t.Fatal("missing photo source dropdown")
		}
		r := button.Bounds
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	}
	openMenu()
	want := []string{"选择新目录…"}
	if platform.SupportsNativeMedia {
		want = append(want, state.SystemPhotosName)
	}
	want = append(want, "-", second, first)
	if !slices.Equal(tt.Menu(), want) {
		t.Fatalf("source menu = %v, want %v", tt.Menu(), want)
	}
	if err := tt.ChooseMenuItem(first); err != nil {
		t.Fatal(err)
	}
	finishScan(reopened)
	tt.Frame()
	if reopened.Root != first || !slices.Equal(reopened.History.Paths, []string{first, second}) {
		t.Fatalf("switched to %q with history %v", reopened.Root, reopened.History.Paths)
	}

	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	openMenu()
	if err := tt.ChooseMenuItem(second); err != nil {
		t.Fatal(err)
	}
	finishScan(reopened)
	if reopened.Root != first || !strings.Contains(reopened.Status, "目录不可用") ||
		!slices.Equal(reopened.History.Paths, []string{first, second}) {
		t.Fatalf("unavailable source changed folder or history: %q, %v, %q",
			reopened.Root, reopened.History.Paths, reopened.Status)
	}
}

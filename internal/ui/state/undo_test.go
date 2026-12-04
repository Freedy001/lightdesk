package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"lightdesk/internal/cull"
	"lightdesk/internal/library"
)

type recordedUndo struct {
	number int
}

func (*recordedUndo) Kind() string  { return "test" }
func (*recordedUndo) Undo(*Browser) {}

func TestUndoManagerOrderAndDepth(t *testing.T) {
	var history UndoManager
	if history.CanUndo() || history.Pop() != nil || history.Len() != 0 {
		t.Fatal("zero-value history should be empty")
	}

	for i := range maxUndoDepth + 2 {
		history.Push(&recordedUndo{number: i})
	}
	if !history.CanUndo() || history.Len() != maxUndoDepth {
		t.Fatalf("history length = %d, want %d", history.Len(), maxUndoDepth)
	}
	for i := maxUndoDepth + 1; i >= 2; i-- {
		cmd, ok := history.Pop().(*recordedUndo)
		if !ok || cmd.number != i {
			t.Fatalf("pop = %v, want command %d", cmd, i)
		}
	}
	if history.Pop() != nil {
		t.Fatal("oldest commands should have been discarded")
	}
	history.Push(&recordedUndo{})
	history.Clear()
	if history.CanUndo() || history.Len() != 0 {
		t.Fatal("clear left commands in history")
	}
}

func TestUndoMixedDeleteAndBurstSelection(t *testing.T) {
	root, trash := t.TempDir(), t.TempDir()
	deleted := filepath.Join(root, "delete.jpg")
	writeTestJPEG(t, deleted, 50, time.Now())
	writeTestJPEG(t, filepath.Join(root, "first.jpg"), 100, time.Now())
	writeTestJPEG(t, filepath.Join(root, "second.jpg"), 150, time.Now())
	lib := library.New(t.TempDir())
	lib.TrashFile = func(path string) (string, error) {
		dest := filepath.Join(trash, filepath.Base(path))
		return dest, os.Rename(path, dest)
	}
	result, err := lib.Scan(t.Context(), root, func(library.Progress) {})
	if err != nil || len(result.Photos) != 3 {
		t.Fatalf("scan = %v, %v", result, err)
	}
	a := New(t.Context(), lib)
	a.SetLibrary(result)
	updates := make(chan func(), 1)
	a.Update = func(apply func()) { updates <- apply }
	applyNext := func() {
		t.Helper()
		select {
		case apply := <-updates:
			apply()
		case <-time.After(5 * time.Second):
			t.Fatal("file operation did not finish")
		}
	}
	for i, photo := range a.Photos {
		if photo.Name == "delete.jpg" {
			a.SetSelected(i, true)
		}
	}
	a.DeleteSelected()
	applyNext()
	if len(a.Photos) != 2 || a.UndoHistory.Len() != 1 {
		t.Fatalf("delete left %d photos and %d undo commands", len(a.Photos), a.UndoHistory.Len())
	}

	a.SetSelected(0, true)
	a.Cull.Groups = []cull.BurstGroup{{ID: "burst", PhotoIndices: []int{0, 1}, RecommendedID: a.Photos[1].ID}}
	a.PickBurstRecommendedOnly("burst")
	if !a.IsSelected(1) || a.IsSelected(0) {
		t.Fatalf("burst selection = %v", a.Selected)
	}

	a.Undo()
	if a.IsSelected(1) || !a.IsSelected(0) || a.UndoBurstAutoPick() || a.UndoHistory.Len() != 1 {
		t.Fatalf("after undoing burst: selection = %v, history = %d", a.Selected, a.UndoHistory.Len())
	}
	if _, err := os.Stat(deleted); !os.IsNotExist(err) {
		t.Fatalf("delete was already undone: stat = %v", err)
	}

	a.Undo()
	applyNext()
	if _, err := os.Stat(deleted); err != nil || a.CanUndo() || len(a.Photos) != 3 {
		t.Fatalf("after undoing delete: stat = %v, canUndo = %v, photos = %d", err, a.CanUndo(), len(a.Photos))
	}
}

func TestUndoBurstAutoPickConsumesOnlyBurstCommand(t *testing.T) {
	a := New(t.Context(), nil)
	a.SetLibrary(library.Result{Photos: []library.Photo{{ID: "old", Size: 10}, {ID: "new", Size: 20}}})
	a.SetSelected(0, true)
	originalOrder := a.Selected[0]
	a.UndoHistory.Push(a.captureBurstAutoPick())
	a.ClearSelection()
	a.SetSelected(1, true)
	fileCmd := &deletePhotosUndoCmd{}
	a.UndoHistory.Push(fileCmd)

	if !a.UndoBurstAutoPick() || a.UndoBurstAutoPick() || a.CanUndoBurstAutoPick() {
		t.Fatal("expected the burst command to be consumed exactly once")
	}
	if a.Selected[0] != originalOrder || a.IsSelected(1) || a.SelectedBytes != 10 {
		t.Fatalf("restored selection = %v, bytes = %d", a.Selected, a.SelectedBytes)
	}
	if a.UndoHistory.Pop() != fileCmd {
		t.Fatal("burst undo consumed the file command")
	}
}

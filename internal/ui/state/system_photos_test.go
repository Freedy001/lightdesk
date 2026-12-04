package state

import (
	"slices"
	"testing"
	"time"

	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
)

func TestSystemPhotosRefreshPreservesSelectionByAssetID(t *testing.T) {
	a := New(t.Context(), server.New(t.TempDir()))
	a.SystemPhotos.Active = true
	a.SetLibrary(server.Result{})
	date := time.Date(2025, 1, 2, 12, 0, 0, 0, time.Local)
	original := systemPhoto(platform.SystemPhoto{ID: "same-ID", Created: date})
	removed := systemPhoto(platform.SystemPhoto{ID: "removed", Created: date})
	a.applySystemPhotos(platform.SystemPhotosSnapshot{}, []server.Photo{original, removed})
	a.SetSelected(0, true)
	a.SetSelected(1, true)
	a.SelectDate(original.Date, 0)
	a.SetSelected(0, true)
	a.SetSelected(1, true)

	edited := systemPhoto(platform.SystemPhoto{ID: original.AssetID, Created: date, Modified: date})
	video := systemPhoto(platform.SystemPhoto{ID: "video", Created: date, Video: true, Duration: 2})
	a.applySystemPhotos(platform.SystemPhotosSnapshot{}, []server.Photo{video, edited})
	if edited.ID == original.ID || len(a.Selected) != 1 || !a.IsSelected(1) || !a.SelectedDates[original.Date] {
		t.Fatalf("selection after a library edit: %v, dates: %v", a.Selected, a.SelectedDates)
	}
	if !a.CanQueueCopy() || a.CanImportToFolder() || a.SelectedPhotoPaths() != nil {
		t.Fatal("expected copy support with no local paths or import target")
	}
	a.Kind = Videos
	a.ApplyFilters()
	if !slices.Equal(a.Filtered, []int{0}) {
		t.Fatalf("video filter: %v", a.Filtered)
	}
	a.Kind = NonRawPhotos
	a.ApplyFilters()
	if !slices.Equal(a.Filtered, []int{1}) {
		t.Fatalf("photo filter: %v", a.Filtered)
	}
}

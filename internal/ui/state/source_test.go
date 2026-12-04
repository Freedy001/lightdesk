package state

import (
	"path/filepath"
	"testing"

	"lightdesk/internal/platform"
)

func TestSourceCapabilitiesFollowActiveSource(t *testing.T) {
	a := Browser{Root: filepath.Join("media", "Camera")}
	local := a.SourceCaps()
	if a.Source() != LocalMedia || !local.MutableFiles || !local.HasFolders || !local.HasFilePaths ||
		!local.HasFileSizes || !local.Watchable || !local.SupportsRAW || !local.SupportsBurstAnalysis ||
		!local.SupportsSimilarSearch || !local.SupportsPrefetch || !local.SupportsSyncBinding ||
		!local.SupportsDragOut || !local.AutoIndexOnLoad || local.SuspendThumbnailsForPreview {
		t.Fatalf("local source capabilities = %+v", local)
	}
	if display := a.SourceDisplay(); display.Name != "Camera" || display.Path != a.Root || display.Title != "照片资料库" {
		t.Fatalf("local source display = %+v", display)
	}

	a.SystemPhotos.Active = true
	a.SystemPhotos.Album = "album-id"
	a.SystemPhotos.Albums = []platform.SystemAlbum{{ID: "album-id", Title: "Favorites"}}
	wantSystem := SourceCapabilities{SuspendThumbnailsForPreview: true, ThumbnailWorkerLimit: 4}
	if a.Source() != SystemMedia || a.SourceCaps() != wantSystem {
		t.Fatalf("system source capabilities = %+v, want %+v", a.SourceCaps(), wantSystem)
	}
	if display := a.SourceDisplay(); display.Name != SystemPhotosName || display.Path != "Apple「照片」" ||
		display.Title != "Favorites" || !display.KeepTitleWidth {
		t.Fatalf("system source display = %+v", display)
	}

	a.SystemPhotos.Active = false
	if a.SourceCaps() != local {
		t.Fatalf("capabilities after switching back = %+v, want %+v", a.SourceCaps(), local)
	}
}

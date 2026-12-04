package state

import "path/filepath"

// MediaSource identifies the active library strategy.
type MediaSource uint8

const (
	LocalMedia MediaSource = iota
	SystemMedia
)

// SourceCapabilities describes what a source supports independently of whether
// the browser is currently ready to perform an operation.
type SourceCapabilities struct {
	MutableFiles                bool
	Watchable                   bool
	HasFolders                  bool
	HasFilePaths                bool
	HasFileSizes                bool
	SupportsRAW                 bool
	SupportsBurstAnalysis       bool
	SupportsSimilarSearch       bool
	SupportsPrefetch            bool
	SupportsSyncBinding         bool
	SupportsDragOut             bool
	AutoIndexOnLoad             bool
	SuspendThumbnailsForPreview bool
	ThumbnailWorkerLimit        int
}

// Source returns the current strategy. Derive it from the active state so that
// source transitions and callers setting the state directly use the same policy.
func (a *Browser) Source() MediaSource {
	if a.SystemPhotos.Active {
		return SystemMedia
	}
	return LocalMedia
}

func (a *Browser) SourceCaps() SourceCapabilities {
	if a.Source() == SystemMedia {
		return SourceCapabilities{
			SuspendThumbnailsForPreview: true,
			ThumbnailWorkerLimit:        4,
		}
	}
	return SourceCapabilities{
		MutableFiles:          true,
		Watchable:             true,
		HasFolders:            true,
		HasFilePaths:          true,
		HasFileSizes:          true,
		SupportsRAW:           true,
		SupportsBurstAnalysis: true,
		SupportsSimilarSearch: true,
		SupportsPrefetch:      true,
		SupportsSyncBinding:   true,
		SupportsDragOut:       true,
		AutoIndexOnLoad:       true,
	}
}

type SourceDisplay struct {
	Name, Path, Title string
	KeepTitleWidth    bool
}

func (a *Browser) SourceDisplay() SourceDisplay {
	if a.Source() == SystemMedia {
		return SourceDisplay{
			Name: SystemPhotosName, Path: "Apple「照片」", Title: a.SystemAlbumTitle(),
			KeepTitleWidth: true,
		}
	}
	display := SourceDisplay{Name: "选择相机或文件夹", Path: "打开本地文件夹或相机磁盘", Title: "照片资料库"}
	if a.Root != "" {
		display.Name, display.Path = filepath.Base(a.Root), a.Root
	}
	return display
}

// RefreshCurrentSource reloads the active source.
func (a *Browser) RefreshCurrentSource() {
	if a.Task != "" || a.Picking {
		return
	}
	if a.Source() == SystemMedia {
		if !a.SystemPhotos.Loading {
			a.RetrySystemPhotos()
		}
		return
	}
	if a.Root != "" {
		a.Scan(a.Root)
	}
}

package state

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"lightdesk/internal/platform"
	"lightdesk/internal/search"
	"lightdesk/internal/library"
)

const SystemPhotosName = "系统照片图库"

type SystemPhotosState struct {
	Active, Loading bool
	Error           string
	Albums          []platform.SystemAlbum
	Album           string

	ctx          context.Context
	cancel       context.CancelFunc
	loadCancel   context.CancelFunc
	requested    string
	libraryDirty bool
}

func (a *Browser) OpenSystemPhotos() {
	if !platform.SupportsNativeMedia || a.Task != "" || a.Picking || a.Update == nil {
		return
	}
	if a.SystemPhotos.Active {
		if a.SystemPhotos.Error != "" {
			a.RetrySystemPhotos()
		}
		return
	}
	a.resetSystemSearch()
	a.SidebarTab = DatesTab
	a.Kind = AllPhotos
	a.Status = ""
	a.SetLibrary(library.Result{})
	a.startSystemPhotos("")
}

func (a *Browser) RetrySystemPhotos() {
	if a.SystemPhotos.Active {
		a.startSystemPhotos(a.SystemPhotos.requested)
	}
}

func (a *Browser) startSystemPhotos(album string) {
	a.stopLocalWatch()
	s := &a.SystemPhotos
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(a.Ctx)
	s.Active = true
	s.ctx, s.cancel, s.requested = ctx, cancel, album
	s.Error, s.Loading = "", true

	a.Jobs.Go(func() {
		changes := make(chan struct{}, 1)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		var stop func()
		defer func() {
			if stop != nil {
				stop()
			}
		}()

		err := platform.AuthorizeSystemPhotos(ctx)
		for ctx.Err() == nil {
			if err == nil && stop == nil {
				stop, err = platform.ObserveSystemPhotos(changes)
			} else if err != nil && stop != nil {
				stop()
				stop = nil
			}

			previous := errorMessage(err)
			a.Update(func() {
				if ctx.Err() != nil {
					return
				}
				if previous != "" {
					a.systemPhotosFailed(previous)
				} else {
					a.reloadSystemPhotos(true)
				}
			})

		wait:
			for {
				select {
				case <-ctx.Done():
					return
				case <-changes:
					err = platform.SystemPhotosStatus()
					break wait
				case <-ticker.C:
					err = platform.SystemPhotosStatus()
					if previous != errorMessage(err) {
						break wait
					}
				}
			}
		}
	})
}

func errorMessage(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *Browser) systemPhotosFailed(message string) {
	s := &a.SystemPhotos
	if s.loadCancel != nil {
		s.loadCancel()
		s.loadCancel = nil
	}
	s.Loading, s.Error, s.Album, s.Albums = false, message, "", nil
	if a.Search.source.IsSystemPhotos() {
		a.Search.photoIndexState.stop()
	}
	a.resetSystemSearch()
	a.SetLibrary(library.Result{})
}

func (a *Browser) leaveSystemPhotos() {
	s := &a.SystemPhotos
	if !s.Active {
		return
	}
	s.cancel()
	a.resetSystemSearch()
	*s = SystemPhotosState{}
	a.SetLibrary(library.Result{})
}

func (a *Browser) OpenSystemAlbum(id string) {
	s := &a.SystemPhotos
	if !s.Active || s.Error != "" || s.requested == id {
		return
	}
	s.requested = id
	a.ClosePreview()
	a.SuspendSystemThumbnails()
	a.reloadSystemPhotos(false)
}

func (a *Browser) SystemAlbumLoading() bool {
	s := &a.SystemPhotos
	return s.Active && s.Loading && s.requested != s.Album
}

func (a *Browser) SystemAlbumTitle() string {
	for _, album := range a.SystemPhotos.Albums {
		if album.ID == a.SystemPhotos.Album {
			return album.Title
		}
	}
	return SystemPhotosName
}

func (a *Browser) reloadSystemPhotos(libraryChanged bool) {
	s := &a.SystemPhotos
	if s.loadCancel != nil {
		s.loadCancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.loadCancel = cancel
	s.Loading, s.Error = true, ""
	s.libraryDirty = s.libraryDirty || libraryChanged
	album, includeLibrary := s.requested, s.libraryDirty
	a.Jobs.Go(func() {
		snapshot, err := platform.ReadSystemPhotos(ctx, album, includeLibrary)
		var media, libPhotos []library.Photo
		if err == nil {
			media = systemMedia(ctx, snapshot.Assets)
			slices.SortFunc(media, library.ComparePhotos)
			if snapshot.Album == "" {
				libPhotos = media
			} else if snapshot.LibraryAssets != nil {
				libPhotos = systemMedia(ctx, snapshot.LibraryAssets)
			}
		}
		a.Update(func() {
			if ctx.Err() != nil {
				return
			}
			defer cancel()
			s.loadCancel = nil
			if err != nil {
				a.systemPhotosFailed(err.Error())
				return
			}
			s.libraryDirty = false
			refreshIndex := libPhotos != nil && a.setSystemSearchPhotos(libPhotos, snapshot.Complete)
			changed := a.applySystemPhotos(snapshot, media)
			if refreshIndex {
				a.refreshSearchIndex(search.IndexOptions{})
				a.refreshSearchCacheInfo()
			}
			if (changed || refreshIndex) && a.ContentResultsActive() {
				a.searchWithFilters(false)
			}
		})
	})
}

func systemMedia(ctx context.Context, assets []platform.SystemPhoto) []library.Photo {
	media := make([]library.Photo, 0, len(assets))
	for _, asset := range assets {
		if ctx.Err() != nil {
			return nil
		}
		media = append(media, systemPhoto(asset))
	}
	return media
}

func (a *Browser) resetSystemSearch() {
	a.suspendSearchForScan()
	a.ClearContentSearch()
	s := &a.Search
	s.setIndexSource(library.PhotoSource{})
	s.IndexPopoverOpen = false
	s.cacheEpoch++
	s.OldCache = search.VersionCacheStats{}
	if a.Lib != nil {
		a.Lib.ClearSystemSearchPhotos()
	}
}

func (a *Browser) setSystemSearchPhotos(photos []library.Photo, complete bool) bool {
	if a.Lib == nil {
		return false
	}
	s := &a.Search
	scope := a.Lib.SetSystemSearchPhotos(photos, complete)
	if scope == s.source && !s.Offline && !s.scanning {
		return false
	}
	s.stopQuery()
	s.setIndexSource(scope)
	s.Offline, s.scanning = false, false
	return true
}

func systemPhoto(asset platform.SystemPhoto) library.Photo {
	kind := "照片"
	if asset.Video {
		kind = library.VideoKind
	}
	date, taken, name := "日期未知", "日期未知", kind
	if !asset.Created.IsZero() {
		created := asset.Created.Local()
		date, taken = created.Format("2006-01-02"), created.Format("2006-01-02 15:04:05")
		name += " " + created.Format("15:04:05")
	}
	// A new edit gets a new cache key. Selection is mapped by the stable PhotoKit ID.
	var edited int64
	if !asset.Modified.IsZero() {
		edited = asset.Modified.UnixNano()
	}
	return library.Photo{
		ID: fmt.Sprintf("photos:%s:%d", asset.ID, edited), AssetID: asset.ID, Name: name,
		Date: date, Taken: taken, DateSource: SystemPhotosName, Kind: kind, Duration: asset.Duration,
		Width: asset.Width, Height: asset.Height, Modified: edited,
	}
}

func (a *Browser) applySystemPhotos(snapshot platform.SystemPhotosSnapshot, media []library.Photo) bool {
	s := &a.SystemPhotos
	s.Loading, s.Albums = false, snapshot.Albums
	sameAlbum := snapshot.Album == s.Album
	s.Album, s.requested = snapshot.Album, snapshot.Album
	if sameAlbum && slices.Equal(a.Photos, media) {
		return false
	}

	selected := make(map[string]uint64, len(a.Selected))
	for i, order := range a.Selected {
		selected[a.Photos[i].AssetID] = order
	}
	active := library.Photo{}
	if a.Preview.Open {
		active = a.Photos[a.Preview.Photo]
	}
	dates, anchor := maps.Clone(a.SelectedDates), a.dateAnchor
	scroll, datesScroll := a.Gallery.Scroll.Y, a.Gallery.Dates.Y
	a.replaceLibrary(library.Result{Photos: media})
	if sameAlbum {
		for date := range dates {
			if a.dateCounts[date] == 0 {
				delete(dates, date)
			}
		}
		a.SelectedDates = dates
		if a.dateCounts[anchor] != 0 {
			a.dateAnchor = anchor
		}
		a.applyBrowseFilters()
		a.Gallery.Scroll.Y, a.Gallery.Dates.Y = scroll, datesScroll
	}
	previewIdx := -1
	for i, photo := range a.Photos {
		if order := selected[photo.AssetID]; order != 0 {
			a.Selected[i] = order
		}
		if active.AssetID != "" && photo.AssetID == active.AssetID {
			previewIdx = i
		}
	}
	if active.AssetID != "" {
		pos := slices.Index(a.Filtered, previewIdx)
		switch {
		case pos < 0:
			a.ClosePreview()
		case a.Photos[previewIdx].ID != active.ID:
			a.OpenPreview(previewIdx, pos)
		default:
			a.Preview.Photo, a.Preview.At = previewIdx, pos
		}
	}
	return true
}

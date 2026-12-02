package state

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
)

const SystemPhotosName = "系统照片图库"

type SystemPhotosState struct {
	Active, Loading bool
	Error           string
	Albums          []platform.SystemAlbum
	Album           string

	ctx        context.Context
	cancel     context.CancelFunc
	loadCancel context.CancelFunc
	requested  string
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
	a.suspendSearchForScan()
	a.ClearContentSearch()
	a.Search.IndexPopoverOpen = false
	a.SidebarTab = DatesTab
	a.Kind = AllPhotos
	a.Status = ""
	a.SetLibrary(server.Result{})
	a.startSystemPhotos("")
}

func (a *Browser) RetrySystemPhotos() {
	if a.SystemPhotos.Active {
		a.startSystemPhotos(a.SystemPhotos.requested)
	}
}

func (a *Browser) startSystemPhotos(album string) {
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
					a.reloadSystemPhotos()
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
	a.SetLibrary(server.Result{})
}

func (a *Browser) leaveSystemPhotos() {
	s := &a.SystemPhotos
	if !s.Active {
		return
	}
	s.cancel()
	*s = SystemPhotosState{}
	a.SetLibrary(server.Result{})
}

func (a *Browser) OpenSystemAlbum(id string) {
	s := &a.SystemPhotos
	if !s.Active || s.Error != "" || s.requested == id {
		return
	}
	s.requested = id
	a.ClosePreview()
	a.SuspendSystemThumbnails()
	a.reloadSystemPhotos()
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

func (a *Browser) reloadSystemPhotos() {
	s := &a.SystemPhotos
	if s.loadCancel != nil {
		s.loadCancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.loadCancel = cancel
	s.Loading, s.Error = true, ""
	album := s.requested
	a.Jobs.Go(func() {
		snapshot, err := platform.ReadSystemPhotos(ctx, album)
		var media []server.Photo
		if err == nil {
			media = make([]server.Photo, 0, len(snapshot.Assets))
			for _, asset := range snapshot.Assets {
				if ctx.Err() != nil {
					return
				}
				media = append(media, systemPhoto(asset))
			}
			slices.SortFunc(media, server.ComparePhotos)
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
			a.applySystemPhotos(snapshot, media)
		})
	})
}

func systemPhoto(asset platform.SystemPhoto) server.Photo {
	kind := "照片"
	if asset.Video {
		kind = server.VideoKind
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
	return server.Photo{
		ID: fmt.Sprintf("photos:%s:%d", asset.ID, edited), AssetID: asset.ID, Name: name,
		Date: date, Taken: taken, DateSource: SystemPhotosName, Kind: kind, Duration: asset.Duration,
		Width: asset.Width, Height: asset.Height, Modified: edited,
	}
}

func (a *Browser) applySystemPhotos(snapshot platform.SystemPhotosSnapshot, media []server.Photo) {
	s := &a.SystemPhotos
	s.Loading, s.Albums = false, snapshot.Albums
	sameAlbum := snapshot.Album == s.Album
	s.Album, s.requested = snapshot.Album, snapshot.Album
	if sameAlbum && slices.Equal(a.Photos, media) {
		return
	}

	selected := make(map[string]uint64, len(a.Selected))
	for i, order := range a.Selected {
		selected[a.Photos[i].AssetID] = order
	}
	active := server.Photo{}
	if a.Preview.Open {
		active = a.Photos[a.Preview.Photo]
	}
	dates, anchor := maps.Clone(a.SelectedDates), a.dateAnchor
	scroll, datesScroll := a.Gallery.Scroll.Y, a.Gallery.Dates.Y
	a.replaceLibrary(server.Result{Photos: media})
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
}

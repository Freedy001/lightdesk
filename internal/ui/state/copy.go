package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/platform"
	"lightdesk/internal/library"
	"lightdesk/internal/ui/copyqueue"
)

const preparingClipboard = "正在准备剪贴板…"

func (a *Browser) CanQueueCopy() bool {
	return !a.Picking && !a.Stopping && (a.Task == "" || a.CopyQueue != nil && !a.CopyQueue.Clipboard)
}

func (a *Browser) CopySelected(byDate bool) {
	if !a.CanQueueCopy() || len(a.Selected) == 0 {
		return
	}
	a.queueCopy(a.selectedMedia(false), byDate)
}

func (a *Browser) ExportDates(dates map[string]bool) {
	if !a.CanQueueCopy() {
		return
	}
	var items []library.Photo
	for _, p := range a.Photos {
		if dates[p.Date] {
			items = append(items, p)
		}
	}
	a.queueCopy(items, true)
}

func (a *Browser) selectedMedia(includePreview bool) []library.Photo {
	indices := a.selectedIndicesOrdered()
	if len(indices) == 0 && includePreview && a.Preview.Open && a.Preview.Photo >= 0 && a.Preview.Photo < len(a.Photos) {
		return []library.Photo{a.Photos[a.Preview.Photo]}
	}
	photos := make([]library.Photo, 0, len(indices))
	for _, index := range indices {
		photos = append(photos, a.Photos[index])
	}
	return photos
}

func (a *Browser) queueCopy(items []library.Photo, byDate bool) {
	if !a.CanQueueCopy() || len(items) == 0 {
		return
	}
	if a.Destination == "" {
		a.PickFolder(false, func() { a.queueCopy(items, byDate) })
		return
	}
	q := a.CopyQueue
	if q == nil {
		q = a.beginCopy(a.Destination)
	}
	if q.Enqueue(items, byDate) {
		a.startCopyBatch(q, nil)
	}
}

func (a *Browser) copySystemPhotosToClipboard(services ui.Services) bool {
	if a.Task != "" || a.Picking || a.Update == nil {
		return false
	}
	photos := a.selectedMedia(true)
	if len(photos) == 0 {
		return false
	}
	changeCount := platform.ClipboardChangeCount()
	q := a.beginCopy("")
	q.Clipboard = true
	q.Enqueue(photos, false)
	a.ShowPreviewToast(preparingClipboard, time.Now())
	a.startCopyBatch(q, func(paths []string) error {
		if platform.ClipboardChangeCount() != changeCount {
			return errors.New("剪贴板内容已更新，请重新复制")
		}
		data, err := transfer.FileData(paths...)
		if err != nil {
			return err
		}
		services.WriteClipboardData(data)
		return nil
	})
	return true
}

func (a *Browser) beginCopy(dest string) *copyqueue.Queue {
	ctx, cancel := context.WithCancel(a.Ctx)
	q := copyqueue.New(ctx, dest, time.Now())
	a.Task, a.cancel, a.Stopping = CopyTask, cancel, false
	a.CopyQueue, a.CopyFailures, a.Status = q, 0, ""
	return q
}

func (a *Browser) startCopyBatch(q *copyqueue.Queue, clipboard func([]string) error) {
	batch, ok := q.NextBatch()
	if !ok {
		return
	}
	a.Jobs.Go(func() {
		var last time.Time
		report := func(p library.Progress) {
			if now := time.Now(); now.Sub(last) >= 120*time.Millisecond {
				last = now
				a.Update(func() {
					q.Progress = p
					q.RecordSpeedSample(now, q.Result.Transferred+p.Transferred)
				})
			}
		}
		var result library.CopyResult
		var paths []string
		var err error
		switch {
		case clipboard != nil:
			result, paths, err = library.StageSystemPhotos(q.Ctx, batch.Photos, report)
		case batch.Photos[0].AssetID != "":
			result, err = library.CopySystemPhotos(q.Ctx, batch.Photos, q.Destination, batch.ByDate, report)
		default:
			ids := make([]string, 0, len(batch.Photos))
			for _, photo := range batch.Photos {
				ids = append(ids, photo.ID)
			}
			result, err = a.Lib.Copy(q.Ctx, ids, q.Destination, batch.ByDate, report)
		}
		finished := time.Now()
		a.Update(func() {
			q.SettleBatch(batch, result, finished)
			if clipboard != nil {
				if len(paths) > 0 {
					if !q.Result.Cancelled && err == nil {
						err = clipboard(paths)
					}
					if q.Result.Cancelled || err != nil {
						os.RemoveAll(filepath.Dir(paths[0]))
					}
				}
				if q.Result.Cancelled || err != nil {
					q.Result.Copied = 0
				}
			}
			if !q.Result.Cancelled && err == nil && q.HasPending() {
				a.startCopyBatch(q, clipboard)
				return
			}
			a.finishCopy(q, err)
			if clipboard != nil && a.Preview.ToastText == preparingClipboard {
				a.ClearPreviewToast()
			}
		})
	})
}

func (a *Browser) finishCopy(q *copyqueue.Queue, err error) {
	a.cancel()
	a.Task, a.cancel, a.Stopping, a.CopyQueue = "", nil, false, nil
	a.Status = q.Status(err)
	a.CopyFailures = len(q.Result.Errors)
	if err != nil && !q.Result.Cancelled {
		a.CopyFailures = q.Total - q.Result.Copied - q.Result.Skipped
	}
}

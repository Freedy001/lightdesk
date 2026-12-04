package state

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/format"
	"os"
	"sync"
	"time"
)

func (a *Browser) PickFolder(source bool, onDestination func()) {
	if a.Task != "" || a.Picking {
		return
	}
	a.Picking = true
	win := a.Window
	options := mygo.OpenDialogOptions{Parent: win, Directory: true}
	if source {
		options.Title = "选择相机磁盘或照片文件夹"
		options.DefaultPath, _ = os.UserHomeDir()
		if a.Root != "" {
			options.DefaultPath = a.Root
		}
	} else {
		options.Title, options.DefaultPath = "选择复制目标文件夹", a.Destination
		options.CreateDirectories = true
	}
	go func() {
		paths, err := mygo.Dialog.Open(options)
		a.Update(func() {
			a.Picking = false
			switch {
			case err != nil:
				a.Status = err.Error()
			case len(paths) > 0 && source:
				a.Scan(paths[0])
			case len(paths) > 0:
				a.Destination = paths[0]
				if onDestination != nil {
					onDestination()
				}
			}
		})
	}()
}

func (a *Browser) Scan(root string) {
	if root == "" {
		a.PickFolder(true, nil)
		return
	}
	if a.Task != "" || a.Picking {
		return
	}
	a.CancelFolderRename()
	a.cancelInFlightLocalRefresh()
	a.leaveSystemPhotos()
	a.ClosePreview()
	a.suspendSearchForScan()
	var pending struct {
		sync.Mutex
		photos      []server.Photo
		directories []string
		total       int
		posted      bool
	}
	var rollback func()
	publish := func(update server.ScanUpdate) {
		pending.Lock()
		pending.photos = append(pending.photos, update.Photos...)
		if update.Directories != nil {
			pending.directories = update.Directories
		}
		pending.total = update.Total
		post := !pending.posted
		pending.posted = true
		pending.Unlock()
		if !post {
			return
		}
		a.Update(func() {
			pending.Lock()
			batch, directories, total := pending.photos, pending.directories, pending.total
			pending.photos, pending.directories, pending.posted = nil, nil, false
			pending.Unlock()
			if a.Stopping {
				return
			}
			if rollback == nil {
				rollback = a.SnapshotLibrary()
				a.SetLibrary(server.Result{Root: update.Root})
			}
			if directories != nil {
				a.Folders.SetDirectories(a.Root, directories)
			}
			a.ScanTotal = max(0, total)
			a.AppendScanPhotos(batch)
			if total >= 0 {
				a.Progress = server.Progress{Phase: "读取拍摄日期", Done: len(a.Photos) + len(a.ScanWaiting), Total: total}
			}
		})
	}
	a.runTask("扫描照片", func(ctx context.Context, report func(server.Progress)) func() {
		result, err := a.Lib.ScanWithUpdates(ctx, root, func(p server.Progress) {
			if p.Total == 0 {
				report(p)
			}
		}, publish)
		return func() {
			defer a.finishSearchScan(false)
			a.ScanTotal = 0
			if err != nil {
				if rollback != nil {
					rollback()
				}
				a.Status = format.Error(err)
				if errors.Is(err, os.ErrNotExist) {
					a.Status = "目录不可用 · " + root
				}
				return
			}
			if rollback == nil || len(a.Photos)+len(a.ScanWaiting) != len(result.Photos) {
				a.SetLibrary(result)
			} else {
				a.Warnings = result.Warnings
			}
			a.Status = fmt.Sprintf("扫描完成 · %d 张照片", len(result.Photos))
			if result.CacheHits > 0 {
				a.Status += fmt.Sprintf(" · 复用 %d 张缓存", result.CacheHits)
			}
			if err := a.History.Record(result.Root); err != nil {
				a.Status += " · 无法保存目录历史"
			}
			a.watchLocalRoot(a.Root)
		}
	})
}

func (a *Browser) runTask(phase string, run func(context.Context, func(server.Progress)) func()) {
	if a.Task != "" || a.Picking {
		return
	}
	ctx, cancel := context.WithCancel(a.Ctx)
	a.Task, a.cancel, a.Stopping = phase, cancel, false
	a.Progress, a.Status = server.Progress{Phase: phase}, ""
	a.Jobs.Go(func() {
		defer cancel()
		var last time.Time
		finish := run(ctx, func(p server.Progress) {
			now := time.Now()
			if now.Sub(last) >= 60*time.Millisecond {
				last = now
				a.Update(func() { a.Progress = p })
			}
		})
		a.Update(func() {
			a.Task, a.cancel, a.Stopping = "", nil, false
			finish()
			a.trySilentLocalRefresh()
		})
	})
}

func (a *Browser) CancelTask() {
	if a.cancel != nil {
		a.cancel()
		a.Stopping = true
	}
}

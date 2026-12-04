package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/sync/gdrive"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/usersettings"
)

func newBrowser(ctx context.Context, lib *library.Library) *state.Browser {
	app := state.New(ctx, lib)
	app.Sync.ProviderFactory = defaultSyncProvider
	return app
}

func defaultSyncProvider(cfg ldsync.Config, tokenFile string) ldsync.RemoteProvider {
	return gdrive.NewProvider(gdrive.Options{
		ClientID:     cfg.OAuthClientID,
		ClientSecret: cfg.OAuthClientSecret,
		TokenFile:    tokenFile,
		UseKeychain:  true,
		Proxy:        cfg.Proxy,
	})
}

// Run opens the photo browser and waits for its background jobs on exit.
func Run() error {
	dir, err := usersettings.Dir()
	if err != nil {
		return fmt.Errorf("无法访问应用数据目录：%w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := newBrowser(ctx, library.New(filepath.Join(dir, "cache")))
	mygo.App.SetName(state.AppName)
	mygo.App.SetPath(mygo.PathUserData, dir)
	if err := app.LoadUserData(dir); err != nil {
		app.Status = "无法读取应用设置 · " + err.Error()
	}
	mygo.Theme.SetSource(app.Theme.Source())
	mygo.App.WhenReady(func() {
		app.Window = mygo.NewWindow(mygo.WindowOptions{
			Title: state.AppTitle, Width: 1400, Height: 920,
			MinWidth: 860, MinHeight: 580,
			StateKey:       "a7c-browser-main",
			TitleBarStyle:  mygo.TitleBarHiddenInset,
			TitleBarHeight: 52,
			Vibrancy:       mygo.VibrancySidebar,
			Content:        ui.View(rootView(app)),
		})
		app.Update = app.Window.Update
		app.Window.OnClosed(func() {
			app.ClosePreview()
			app.CloseVideoView()
			cancel()
		})
		app.StartPhotoSearch()
		app.StartCloudSync()
		app.StartLocalWatch()
		app.RestoreSource()
		app.Jobs.Go(func() {
			cutoff := time.Now().AddDate(0, 0, -library.CacheRetentionDays)
			if err := app.Lib.PruneCache(ctx, cutoff); err != nil && ctx.Err() == nil {
				app.Update(func() { app.Status = "缓存清理未完成：" + err.Error() })
			}
		})
	})
	err = mygo.App.Run()
	cancel()
	app.CloseLocalWatch()
	app.Jobs.Wait()
	app.CloseCloudSync()
	app.ClosePhotoSearch()
	return err
}

package ui

import (
	"context"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/usersettings"
)

// Run opens the photo browser and waits for its background jobs on exit.
func Run(lib *server.Library) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := state.New(ctx, lib)
	mygo.App.SetName(state.AppName)
	if dir, err := usersettings.Dir(state.AppName); err != nil {
		app.Status = "无法访问应用设置 · " + err.Error()
	} else {
		mygo.App.SetPath(mygo.PathUserData, dir)
		if err := app.LoadUserData(dir); err != nil {
			app.Status = "无法读取应用设置 · " + err.Error()
		}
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
		app.Window.OnClosed(cancel)
		app.StartPhotoSearch()
		app.RestoreSource()
		app.Jobs.Go(func() {
			cutoff := time.Now().AddDate(0, 0, -server.CacheRetentionDays)
			if err := app.Lib.PruneCache(ctx, cutoff); err != nil && ctx.Err() == nil {
				app.Update(func() { app.Status = "缓存清理未完成：" + err.Error() })
			}
		})
	})
	err := mygo.App.Run()
	cancel()
	app.Jobs.Wait()
	app.ClosePhotoSearch()
	return err
}

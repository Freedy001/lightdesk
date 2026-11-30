package ui

import (
	"context"
	"time"

	"a7c-browser/internal/server"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Run opens the photo browser and waits for its background jobs on exit.
func Run(lib *server.Library) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := newBrowser(ctx, lib)
	mygo.App.SetName("A7C Browser")
	mygo.App.WhenReady(func() {
		app.window = mygo.NewWindow(mygo.WindowOptions{
			Title: "A7C Browser", Width: 1400, Height: 920,
			MinWidth: 860, MinHeight: 580,
			StateKey:       "a7c-browser-main",
			TitleBarStyle:  mygo.TitleBarHiddenInset,
			TitleBarHeight: 52,
			Vibrancy:       mygo.VibrancySidebar,
			Content:        ui.View(app.view),
		})
		app.update = app.window.Update
		app.window.OnClosed(cancel)
		app.jobs.Go(func() {
			cutoff := time.Now().AddDate(0, 0, -server.CacheRetentionDays)
			if err := app.lib.PruneCache(ctx, cutoff); err != nil && ctx.Err() == nil {
				app.update(func() { app.status = "缓存清理未完成：" + err.Error() })
			}
		})
	})
	err := mygo.App.Run()
	cancel()
	app.jobs.Wait()
	return err
}

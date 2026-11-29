package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"a7c-browser/internal/library"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	cache, err := os.UserCacheDir()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := newBrowser(ctx, library.New(filepath.Join(cache, "a7c-browser")))
	mygo.App.SetName("A7C Browser")
	mygo.App.WhenReady(func() {
		app.window = mygo.NewWindow(mygo.WindowOptions{
			Title: "A7C Browser", Width: 1400, Height: 920,
			MinWidth: 860, MinHeight: 580, Content: ui.View(app.view),
		})
		app.update = app.window.Update
		app.window.OnClosed(cancel)
		app.jobs.Go(func() {
			cutoff := time.Now().AddDate(0, 0, -library.CacheRetentionDays)
			if err := app.lib.PruneCache(ctx, cutoff); err != nil && ctx.Err() == nil {
				app.update(func() { app.status = "缓存清理未完成：" + err.Error() })
			}
		})
	})
	err = mygo.App.Run()
	cancel()
	app.jobs.Wait()
	if err != nil {
		log.Println(err)
		os.Exit(1)
	}
}

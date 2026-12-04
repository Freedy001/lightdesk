package state

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"lightdesk/internal/cull"
	"lightdesk/internal/search"
	"lightdesk/internal/ui/theme"
	"lightdesk/internal/ui/usersettings"
)

// LoadUserData loads saved appearance, gallery layout, and recent sources from dir.
func (a *Browser) LoadUserData(dir string) error {
	a.themeFile = filepath.Join(dir, "appearance")
	a.Gallery.layoutFile = filepath.Join(dir, "gallery-layout")
	a.Search.configFile = filepath.Join(dir, "search-config.json")
	a.Search.defaultModelsDir = search.DefaultModelsDir(dir)
	a.Cull.configFile = filepath.Join(dir, "cull-config.json")
	a.Sync.userDataDir = dir
	a.Sync.configFile = filepath.Join(dir, "sync-config.json")
	a.Sync.dbFile = filepath.Join(dir, "cache", "sync.sqlite3")
	a.Sync.tokenFile = filepath.Join(dir, "gdrive-token.json")
	var themeErr, historyErr error
	a.Theme, themeErr = theme.ReadMode(a.themeFile)
	a.History, historyErr = usersettings.ReadSourceHistory(filepath.Join(dir, "source-history.json"))
	return errors.Join(themeErr, historyErr, a.loadGalleryLayout(), a.loadCullConfig(), a.loadSyncConfig())
}

func (a *Browser) loadCullConfig() error {
	cfg := cull.DefaultConfig()
	if a.Cull.configFile != "" {
		if err := usersettings.ReadJSON(a.Cull.configFile, &cfg); err != nil && !errors.Is(err, os.ErrNotExist) {
			a.Cull.Config = cull.DefaultConfig()
			return err
		}
	}
	cfg.Normalize()
	a.Cull.Config = cfg
	return nil
}

func (a *Browser) loadGalleryLayout() error {
	a.Gallery.CompactSquares = false
	data, err := os.ReadFile(a.Gallery.layoutFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	switch strings.TrimSpace(string(data)) {
	case "aspect":
	case "square":
		a.Gallery.CompactSquares = true
	default:
		return errors.New("无法识别已保存的图库布局")
	}
	return nil
}

// SetGalleryCompactSquares changes the grid layout while keeping the current row in view.
func (a *Browser) SetGalleryCompactSquares(square bool) {
	g := &a.Gallery
	if g.CompactSquares == square {
		return
	}
	a.CancelGalleryDrag()
	previous := a.GridLayout(g.Width, a.GalleryTopInset())
	g.CompactSquares = square
	if count := a.GalleryCount(); count > 0 && g.Scroll.Y > 0 && g.Width > 0 && g.Height > 0 {
		current := a.GridLayout(g.Width, previous.Top)
		pos := min(int(g.Scroll.Y/previous.RowStride())*previous.Cols, count-1)
		oldRowY := previous.Rect(pos).Y - previous.Top
		newRowY := current.Rect(pos).Y - current.Top
		rowProgress := min(1, (g.Scroll.Y-oldRowY)/previous.RowStride())
		g.Scroll.Y = min(newRowY+rowProgress*current.RowStride(), max(0, current.Content-g.Height))
		g.LastScrollY, g.ScrollDir = g.Scroll.Y, 0
	}
	if g.layoutFile != "" {
		mode := "aspect\n"
		if square {
			mode = "square\n"
		}
		if err := usersettings.WriteFile(g.layoutFile, []byte(mode)); err != nil {
			a.Status = "无法保存图库布局 · " + err.Error()
		}
	}
}

// RestoreSource scans the most recently opened folder, if any.
func (a *Browser) RestoreSource() {
	if len(a.History.Paths) > 0 {
		a.Scan(a.History.Paths[0])
	}
}

// EffectiveDark reports whether dark appearance is currently active.
func (a *Browser) EffectiveDark(systemDark bool) bool {
	return a.Theme.Dark(systemDark)
}

// SetThemeMode updates the theme mode, notifies the OS window, and persists it.
func (a *Browser) SetThemeMode(mode theme.Mode) {
	a.Theme = mode
	if a.Window != nil {
		mygo.Theme.SetSource(mode.Source())
	}
	if a.themeFile != "" {
		if err := theme.WriteMode(a.themeFile, mode); err != nil {
			a.Status = "无法保存外观设置 · " + err.Error()
		}
	}
}

// ToggleTheme switches between explicit light and dark modes.
func (a *Browser) ToggleTheme(currentDark bool) {
	if currentDark {
		a.SetThemeMode(theme.Light)
	} else {
		a.SetThemeMode(theme.Dark)
	}
}

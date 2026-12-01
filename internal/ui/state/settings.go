package state

import (
	"errors"
	"path/filepath"

	"github.com/egoist/mygo"
	"lightdesk/internal/search"
	"lightdesk/internal/ui/theme"
	"lightdesk/internal/ui/usersettings"
)

// LoadUserData loads saved appearance mode, recent source history, and search config paths from dir.
func (a *Browser) LoadUserData(dir string) error {
	a.themeFile = filepath.Join(dir, "appearance")
	a.Search.configFile = filepath.Join(dir, "search-config.json")
	a.Search.defaultModelsDir = search.DefaultModelsDir(dir)
	var themeErr, historyErr error
	a.Theme, themeErr = theme.ReadMode(a.themeFile)
	a.History, historyErr = usersettings.ReadSourceHistory(filepath.Join(dir, "source-history.json"))
	return errors.Join(themeErr, historyErr)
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

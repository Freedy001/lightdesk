package theme

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"lightdesk/internal/ui/usersettings"
)

// Mode selects light, dark, or system-following appearance.
type Mode uint8

const (
	System Mode = iota
	Light
	Dark
)

// Dark reports whether this mode resolves to dark appearance given systemDark.
func (m Mode) Dark(systemDark bool) bool {
	switch m {
	case Light:
		return false
	case Dark:
		return true
	default:
		return systemDark
	}
}

// Source converts Mode to the underlying mygo.ThemeSource.
func (m Mode) Source() mygo.ThemeSource {
	switch m {
	case Light:
		return mygo.ThemeLight
	case Dark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

// ReadMode reads a persisted appearance mode from file, defaulting to System if absent.
func ReadMode(file string) (Mode, error) {
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return System, nil
	}
	if err != nil {
		return System, err
	}
	switch mygo.ThemeSource(strings.TrimSpace(string(data))) {
	case mygo.ThemeLight:
		return Light, nil
	case mygo.ThemeDark:
		return Dark, nil
	case mygo.ThemeSystem:
		return System, nil
	default:
		return System, fmt.Errorf("无法识别已保存的外观模式")
	}
}

// WriteMode atomically persists mode to file.
func WriteMode(file string, mode Mode) error {
	return usersettings.WriteFile(file, []byte(string(mode.Source())+"\n"))
}

package usersettings

import (
	"errors"
	"os"
	"path/filepath"
)

// Dir returns (creating if needed) the per-user data directory for the app,
// falling back to a legacy directory when only that one exists.
func Dir(appName string) (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(config, appName)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		legacy := filepath.Join(config, "A7C Browser")
		if info, err := os.Stat(legacy); err == nil && info.IsDir() {
			dir = legacy
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

// WriteFile atomically replaces path with data.
func WriteFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

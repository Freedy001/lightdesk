package usersettings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

const MaxRecentSources = 10

type SourceHistory struct {
	File  string
	Paths []string
}

func ReadSourceHistory(file string) (SourceHistory, error) {
	history := SourceHistory{File: file}
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return history, nil
	}
	if err != nil {
		return history, err
	}
	var paths []string
	if err := json.Unmarshal(data, &paths); err != nil {
		return history, err
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			continue
		}
		path = filepath.Clean(path)
		if !slices.Contains(history.Paths, path) {
			history.Paths = append(history.Paths, path)
		}
		if len(history.Paths) == MaxRecentSources {
			break
		}
	}
	return history, nil
}

func (h *SourceHistory) Record(path string) error {
	h.Paths = slices.DeleteFunc(h.Paths, func(previous string) bool { return previous == path })
	h.Paths = slices.Insert(h.Paths, 0, path)
	if len(h.Paths) > MaxRecentSources {
		h.Paths = h.Paths[:MaxRecentSources]
	}
	if h.File == "" {
		return nil
	}
	data, err := json.Marshal(h.Paths)
	if err != nil {
		return err
	}
	return WriteFile(h.File, append(data, '\n'))
}

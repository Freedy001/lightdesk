package usersettings

import (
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
	var paths []string
	if err := ReadJSON(file, &paths); err != nil {
		if os.IsNotExist(err) {
			return history, nil
		}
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
	return WriteJSON(h.File, h.Paths, "")
}

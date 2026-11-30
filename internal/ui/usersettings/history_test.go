package usersettings

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func TestSourceHistoryKeepsLatestDistinctPaths(t *testing.T) {
	root := t.TempDir()
	history := SourceHistory{File: filepath.Join(root, "source-history.json")}
	var folders []string
	for i := range MaxRecentSources + 2 {
		path := filepath.Join(root, fmt.Sprintf("folder-%02d", i))
		folders = append(folders, path)
		if err := history.Record(path); err != nil {
			t.Fatal(err)
		}
	}
	picked := folders[len(folders)-2]
	if err := history.Record(picked); err != nil {
		t.Fatal(err)
	}
	stored, err := ReadSourceHistory(history.File)
	if err != nil {
		t.Fatal(err)
	}
	want := folders[2:]
	slices.Reverse(want)
	want[0], want[1] = want[1], want[0]
	if !slices.Equal(stored.Paths, want) {
		t.Fatalf("history = %v, want %v", stored.Paths, want)
	}
}

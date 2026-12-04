package usersettings

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestJSONRoundTripPreservesDefaultsAndFormatting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	type config struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled,omitempty"`
	}
	if err := WriteJSON(path, config{Name: "Lightdesk"}, "  "); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "{\n  \"name\": \"Lightdesk\"\n}\n"; got != want {
		t.Fatalf("written JSON = %q, want %q", got, want)
	}
	got := config{Enabled: true}
	if err := ReadJSON(path, &got); err != nil {
		t.Fatal(err)
	}
	if got != (config{Name: "Lightdesk", Enabled: true}) {
		t.Fatalf("decoded config = %+v", got)
	}
	if err := ReadJSON(path+".missing", &got); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file error = %v", err)
	}
}

func TestWriteJSONReplacesFileAndPreservesItOnMarshalError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := WriteJSON(path, 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, 2, ""); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, math.Inf(1), ""); err == nil {
		t.Fatal("expected an error encoding infinity")
	}
	var want int
	if err := ReadJSON(path, &want); err != nil || want != 2 {
		t.Fatalf("replacement = %d, %v", want, err)
	}
	blocked := filepath.Join(dir, "directory")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(blocked, 3, ""); err == nil {
		t.Fatal("expected an error replacing a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("directory after writes = %v, %v", entries, err)
	}
}

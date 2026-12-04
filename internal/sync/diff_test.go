package sync

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestScanLocalTreeAndHashes(t *testing.T) {
	root := t.TempDir()
	write := func(name string) {
		t.Helper()
		filename := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{
		"cafe\u0301/photo.jpg", ".DS_Store", "Thumbs.db", ".lightdesk/library.json",
		"._photo", "skip.tmp/child", "sample.part", "bad:name/child", "bad\\name.jpg",
	} {
		write(name)
	}
	if err := os.Symlink(filepath.Join(root, "cafe\u0301"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	files, warnings, err := ScanLocalTree(root)
	if err != nil || len(files) != 2 || !files["café"].IsDir || len(warnings) != 2 {
		t.Fatalf("files = %+v, warnings = %v, error = %v", files, warnings, err)
	}
	file := files["café/photo.jpg"]
	if file.Size != 3 || file.IsDir || file.RelPath != "café/photo.jpg" {
		t.Fatalf("scanned file = %+v", file)
	}
	if md5, err := FileMD5(file.AbsPath); err != nil || md5 != "900150983cd24fb0d6963f7d28e17f72" {
		t.Fatalf("md5 = %q, %v", md5, err)
	}
	if hash := RelPathHash("./cafe\u0301\\photo.jpg"); len(hash) != 16 || hash != RelPathHash("café/photo.jpg") {
		t.Fatalf("path hash = %q", hash)
	}
}

func TestThreeWayDiffMatrix(t *testing.T) {
	const (
		absent = iota
		original
		edited
		sameEdit
		touched
	)
	stamp := time.Unix(1, 0)
	cases := []struct {
		name          string
		local, remote int
		baseline      bool
		mode          SyncMode
		safe          bool
		want          ActionKind
		hashes        int
	}{
		{"unchanged", original, original, true, ModeMirror, true, ActionNoop, 0},
		{"new local", edited, absent, false, ModeMirror, true, ActionUpload, 0},
		{"new remote", absent, edited, false, ModeMirror, true, ActionDownload, 0},
		{"new matching", edited, sameEdit, false, ModeMirror, true, ActionConverge, 1},
		{"new conflict", edited, edited, false, ModeMirror, true, ActionConflict, 1},
		{"local edit", edited, original, true, ModeMirror, true, ActionUpload, 1},
		{"remote edit", original, edited, true, ModeMirror, true, ActionDownload, 0},
		{"matching edits", edited, sameEdit, true, ModeMirror, true, ActionConverge, 1},
		{"conflicting edits", edited, edited, true, ModeMirror, true, ActionConflict, 1},
		{"local touch", touched, original, true, ModeMirror, true, ActionConverge, 1},
		{"remote touch", original, touched, true, ModeMirror, true, ActionConverge, 0},
		{"local removed safe", absent, original, true, ModeMirror, true, ActionNoop, 0},
		{"local removed mirror", absent, original, true, ModeMirror, false, ActionTrashRemote, 0},
		{"remote removed safe", original, absent, true, ModeMirror, true, ActionTrashLocal, 0},
		{"remote removed mirror", original, absent, true, ModeMirror, false, ActionTrashLocal, 0},
		{"both removed", absent, absent, true, ModeMirror, false, ActionPruneBase, 0},
		{"remote edit outlives local delete", absent, edited, true, ModeMirror, false, ActionDownload, 0},
		{"local edit outlives remote delete", edited, absent, true, ModeMirror, false, ActionUpload, 1},
		{"upload only edits", edited, original, true, ModeUploadOnly, false, ActionUpload, 1},
		{"upload only remote edit", original, edited, true, ModeUploadOnly, false, ActionNoop, 0},
		{"upload only local removed", absent, original, true, ModeUploadOnly, false, ActionNoop, 0},
		{"upload only remote removed", original, absent, true, ModeUploadOnly, false, ActionUpload, 0},
		{"upload only remote edit with local delete", absent, edited, true, ModeUploadOnly, false, ActionNoop, 0},
		{"pull only edits", original, edited, true, ModePullOnly, false, ActionDownload, 0},
		{"pull only local edit", edited, original, true, ModePullOnly, false, ActionNoop, 1},
		{"pull only local removed", absent, original, true, ModePullOnly, false, ActionDownload, 0},
		{"pull only remote removed", original, absent, true, ModePullOnly, false, ActionTrashLocal, 0},
		{"pull only retains local edit with remote delete", edited, absent, true, ModePullOnly, false, ActionNoop, 1},
		{"directional conflict", edited, edited, true, ModeUploadOnly, false, ActionConflict, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := map[string]LocalFile{}
			base := map[string]SyncEntry{}
			remote := map[string]RemoteItem{}
			if tc.local != absent {
				file := LocalFile{RelPath: "file", AbsPath: "/file", Mtime: stamp.UnixNano(), Size: 5}
				if tc.local != original {
					file.Mtime++
				}
				local["file"] = file
			}
			if tc.remote != absent {
				file := RemoteItem{ID: "id", RelPath: "file", Size: 5, MD5: "base", ModifiedTime: stamp}
				if tc.remote != original {
					file.ModifiedTime = stamp.Add(time.Second)
				}
				switch tc.remote {
				case edited:
					file.MD5 = "remote"
				case sameEdit:
					file.MD5 = "local"
				}
				remote["file"] = file
			}
			if tc.baseline {
				base["file"] = SyncEntry{RelPath: "file", BaseSize: 5, BaseLocalMtime: stamp.UnixNano(),
					BaseRemoteMtime: stamp.UnixNano(), DriveFileID: "id", BaseMD5: "base"}
			}
			count := 0
			plan, err := ComputePlan(local, base, remote, DiffOptions{Mode: tc.mode, SafeDelete: tc.safe,
				ComputeMD5: func(string) (string, error) {
					count++
					if tc.local == touched {
						return "base", nil
					}
					return "local", nil
				},
			})
			if err != nil || count != tc.hashes {
				t.Fatalf("hash calls = %d, error = %v; wanted %d calls", count, err, tc.hashes)
			}
			if tc.want == ActionNoop && len(plan) == 0 {
				return
			}
			if len(plan) != 1 || plan[0].Kind != tc.want || plan[0].RelPath != "file" {
				t.Fatalf("plan = %+v; want %d", plan, tc.want)
			}
		})
	}
}

func TestDiffOrderingAndParentRestoration(t *testing.T) {
	local := map[string]LocalFile{
		"z": {IsDir: true}, "z/dir": {IsDir: true}, "z/dir/file": {Size: 1},
		"b": {IsDir: true}, "old": {IsDir: true}, "old/edited": {Size: 2}, "a": {Size: 1},
	}
	remote := map[string]RemoteItem{
		"r": {IsDir: true}, "r/sub": {IsDir: true}, "r/sub/file": {Size: 1},
		"gone": {IsDir: true}, "gone/sub": {IsDir: true}, "gone/sub/file": {Size: 1, MD5: "same"},
	}
	base := map[string]SyncEntry{
		"gone": {IsDir: true}, "gone/sub": {IsDir: true}, "gone/sub/file": {BaseSize: 1, BaseMD5: "same"},
		"old": {IsDir: true}, "old/edited": {BaseSize: 1, BaseMD5: "same"},
	}
	plan, err := ComputePlan(local, base, remote, DiffOptions{ComputeMD5: func(string) (string, error) { return "edit", nil }})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, action := range plan {
		paths = append(paths, action.RelPath)
	}
	want := []string{"b", "old", "r", "z", "r/sub", "z/dir", "a", "old/edited", "r/sub/file", "z/dir/file",
		"gone/sub/file", "gone/sub", "gone"}
	if !slices.Equal(paths, want) || plan[1].Kind != ActionEnsureRemoteDir || plan[7].Kind != ActionUpload {
		t.Fatalf("paths = %v; want %v; plan = %+v", paths, want, plan)
	}

	hashErr := errors.New("cannot hash")
	if _, err := ComputePlan(local, base, remote, DiffOptions{ComputeMD5: func(string) (string, error) {
		return "", hashErr
	}}); !errors.Is(err, hashErr) {
		t.Fatalf("hash error = %v", err)
	}
}

func TestDiffKeepsPersistedConflictOnBaselineOnlyChangePage(t *testing.T) {
	local := map[string]LocalFile{"photo": {Size: 5, Mtime: 2, MD5: "local"}}
	base := map[string]SyncEntry{"photo": {
		DriveFileID: "f", BaseSize: 4, BaseMD5: "base", BaseLocalMtime: 1,
		BaseRemoteMtime: 1, DriveRevision: "1", State: EntryConflict,
	}}
	remote := map[string]RemoteItem{"photo": {ID: "f", Size: 4, MD5: "base", ModifiedTime: time.Unix(0, 1), Revision: "1"}}
	if plan, err := ComputePlan(local, base, remote, DiffOptions{}); err != nil || len(plan) != 0 {
		t.Fatalf("baseline-only page planned work over a persisted conflict: %+v, %v", plan, err)
	}
	remote["photo"] = RemoteItem{ID: "f", Size: 5, MD5: "local", ModifiedTime: time.Unix(0, 2), Revision: "2"}
	if plan, err := ComputePlan(local, base, remote, DiffOptions{}); err != nil || len(plan) != 1 || plan[0].Kind != ActionConverge {
		t.Fatalf("matching fresh remote update = %+v, %v", plan, err)
	}
}

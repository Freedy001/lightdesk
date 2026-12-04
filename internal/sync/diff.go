package sync

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type ActionKind int

const (
	ActionNoop ActionKind = iota
	ActionEnsureRemoteDir
	ActionEnsureLocalDir
	ActionUpload
	ActionDownload
	ActionConverge
	ActionConflict
	ActionTrashRemote
	ActionTrashLocal
	ActionPruneBase
)

type SyncAction struct {
	Kind    ActionKind
	RelPath string
	IsDir   bool
	Local   *LocalFile
	Remote  *RemoteItem
	Base    *SyncEntry
	Reason  string
}

type DiffOptions struct {
	Mode       SyncMode
	SafeDelete bool
	ComputeMD5 func(absPath string) (string, error)
}

func FileMD5(absPath string) (string, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func RelPathHash(relPath string) string {
	hash := sha256.Sum256([]byte(NormalizeRelPath(relPath)))
	return hex.EncodeToString(hash[:8])
}

func ScanLocalTree(localRoot string) (map[string]LocalFile, []string, error) {
	files := make(map[string]LocalFile)
	var warnings []string
	root, err := filepath.Abs(localRoot)
	if err != nil {
		return nil, nil, err
	}
	err = filepath.WalkDir(root, func(abs string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if abs == root {
			if !entry.IsDir() {
				return fmt.Errorf("同步根路径必须是目录: %s", root)
			}
			return nil
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return nil
		}
		native, err := filepath.Rel(root, abs)
		if err != nil {
			return err
		}
		rel := NormalizeRelPath(native)
		if !ShouldIgnorePath(rel) {
			reason := ValidateCrossPlatformPath(rel)
			if strings.Contains(filepath.ToSlash(native), "\\") {
				reason = "文件名包含反斜杠"
			}
			if _, exists := files[rel]; exists {
				reason = "规范化后与另一条路径重名"
			}
			if reason == "" {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				files[rel] = LocalFile{RelPath: rel, AbsPath: abs, IsDir: info.IsDir(), Size: info.Size(), Mtime: info.ModTime().UnixNano()}
				return nil
			}
			warnings = append(warnings, native+": "+reason)
		}
		if entry.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	return files, warnings, err
}

func ComputePlan(local map[string]LocalFile, base map[string]SyncEntry, remote map[string]RemoteItem, opts DiffOptions) ([]SyncAction, error) {
	opts.Mode = opts.Mode.Normalize()
	if opts.ComputeMD5 == nil {
		opts.ComputeMD5 = FileMD5
	}
	actions := make(map[string]SyncAction, len(local)+len(remote))
	for p, item := range local {
		actions[p] = SyncAction{RelPath: p, IsDir: item.IsDir, Local: &item}
	}
	for p, item := range remote {
		if item.Trashed {
			continue
		}
		a := actions[p]
		a.RelPath, a.Remote = p, &item
		if a.Local == nil {
			a.IsDir = item.IsDir
		}
		actions[p] = a
	}
	for p, item := range base {
		a := actions[p]
		a.RelPath, a.Base = p, &item
		if a.Local == nil && a.Remote == nil {
			a.IsDir = item.IsDir
		}
		actions[p] = a
	}
	for p, a := range actions {
		if err := chooseAction(&a, opts); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		actions[p] = a
	}

	// A file at a directory path blocks operations on its descendants.
	for p, a := range actions {
		for parent := path.Dir(p); parent != "." && parent != "/"; parent = path.Dir(parent) {
			dir := actions[parent]
			if dir.Local != nil && dir.Remote != nil && dir.Local.IsDir != dir.Remote.IsDir {
				a.Kind, a.Reason = ActionNoop, ""
				actions[p] = a
				break
			}
		}
	}

	// Restoring a changed descendant also restores its missing parent directories.
	for _, a := range actions {
		if a.Kind == ActionNoop && a.Reason == "" {
			continue
		}
		for parent := path.Dir(a.RelPath); parent != "." && parent != "/"; parent = path.Dir(parent) {
			dir, exists := actions[parent]
			if !exists {
				continue
			}
			switch {
			case a.Kind == ActionUpload || a.Kind == ActionEnsureRemoteDir:
				if dir.Remote == nil && dir.Local != nil && dir.Local.IsDir {
					dir.Kind, dir.Reason = ActionEnsureRemoteDir, "restore parent directory"
				}
			case a.Kind == ActionDownload || a.Kind == ActionEnsureLocalDir:
				if dir.Local == nil && dir.Remote != nil && dir.Remote.IsDir {
					dir.Kind, dir.Reason = ActionEnsureLocalDir, "restore parent directory"
				}
			case a.Kind == ActionConflict || a.Reason == "local change":
				if dir.Kind == ActionTrashRemote || dir.Kind == ActionTrashLocal {
					dir.Kind = ActionNoop
				}
			}
			actions[parent] = dir
		}
	}
	plan := make([]SyncAction, 0, len(actions))
	for _, a := range actions {
		if a.Kind != ActionNoop {
			plan = append(plan, a)
		}
	}
	sort.Slice(plan, func(i, j int) bool {
		left, right := plan[i], plan[j]
		lg, rg := actionGroup(left.Kind), actionGroup(right.Kind)
		if lg != rg {
			return lg < rg
		}
		ld, rd := strings.Count(left.RelPath, "/"), strings.Count(right.RelPath, "/")
		if lg != 1 && ld != rd {
			if lg == 0 {
				return ld < rd
			}
			return ld > rd
		}
		return left.RelPath < right.RelPath
	})
	return plan, nil
}

func actionGroup(kind ActionKind) int {
	switch kind {
	case ActionEnsureRemoteDir, ActionEnsureLocalDir:
		return 0
	case ActionTrashRemote, ActionTrashLocal, ActionPruneBase:
		return 2
	default:
		return 1
	}
}

func chooseAction(a *SyncAction, opts DiffOptions) error {
	l, r, b := a.Local, a.Remote, a.Base
	hashLocal := func() error {
		if l.MD5 != "" {
			return nil
		}
		if b != nil && !b.IsDir && l.Size == b.BaseSize && l.Mtime == b.BaseLocalMtime && b.BaseMD5 != "" {
			l.MD5 = b.BaseMD5
			return nil
		}
		md5, err := opts.ComputeMD5(l.AbsPath)
		l.MD5 = md5
		return err
	}
	upload := func() {
		a.Reason = "local change"
		if opts.Mode == ModePullOnly {
			return
		}
		a.Kind = ActionUpload
		if l.IsDir {
			a.Kind = ActionEnsureRemoteDir
		}
	}
	download := func() {
		if opts.Mode == ModeUploadOnly {
			return
		}
		a.Kind, a.Reason = ActionDownload, "remote change"
		if r.IsDir {
			a.Kind = ActionEnsureLocalDir
		}
	}

	switch {
	case l == nil && r == nil:
		a.Kind, a.Reason = ActionPruneBase, "removed on both sides"
		return nil
	case l != nil && r != nil && l.IsDir != r.IsDir:
		a.Kind, a.Reason = ActionConflict, "file and directory share a path"
		return nil
	case l != nil && r != nil && l.IsDir:
		if b == nil || !b.IsDir || b.DriveFileID != r.ID {
			a.Kind, a.Reason = ActionConverge, "directory exists on both sides"
		}
		return nil
	}

	localChanged := l != nil && (b == nil || l.IsDir != b.IsDir)
	if l != nil && b != nil && !l.IsDir && !b.IsDir && (l.Size != b.BaseSize || l.Mtime != b.BaseLocalMtime) {
		if err := hashLocal(); err != nil {
			return err
		}
		localChanged = l.Size != b.BaseSize || b.BaseMD5 == "" || !strings.EqualFold(l.MD5, b.BaseMD5)
	}
	remoteChanged := r != nil && (b == nil || r.IsDir != b.IsDir)
	if r != nil && b != nil && !r.IsDir && !b.IsDir {
		if r.MD5 != "" && b.BaseMD5 != "" {
			remoteChanged = r.Size != b.BaseSize || !strings.EqualFold(r.MD5, b.BaseMD5)
		} else {
			remoteChanged = r.Size != b.BaseSize || r.ModifiedTime.UnixNano() != b.BaseRemoteMtime || r.Revision != b.DriveRevision || r.ID != b.DriveFileID
		}
	}

	conflicted := b != nil && b.State == EntryConflict
	if conflicted && l != nil && r != nil {
		// The engine can reconstruct the remote tree from the baseline on an empty
		// change page. Keep the recorded conflict until fresh remote data arrives.
		if !remoteChanged && r.ID == b.DriveFileID && r.Revision == b.DriveRevision &&
			r.ModifiedTime.UnixNano() == b.BaseRemoteMtime {
			return nil
		}
		localChanged, remoteChanged = true, true
	}

	switch {
	case l == nil:
		if remoteChanged || conflicted {
			download()
		} else if opts.Mode != ModeUploadOnly {
			if opts.Mode == ModePullOnly {
				download()
			} else if !opts.SafeDelete {
				a.Kind, a.Reason = ActionTrashRemote, "local deletion"
			}
		}
	case r == nil:
		if localChanged || opts.Mode == ModeUploadOnly || conflicted {
			upload()
		} else {
			a.Kind, a.Reason = ActionTrashLocal, "remote deletion"
		}
	case localChanged && remoteChanged:
		if err := hashLocal(); err != nil {
			return err
		}
		if r.MD5 != "" && strings.EqualFold(l.MD5, r.MD5) {
			a.Kind, a.Reason = ActionConverge, "matching content"
		} else {
			a.Kind, a.Reason = ActionConflict, "different changes on both sides"
		}
	case localChanged:
		upload()
	case remoteChanged:
		download()
	case l.Mtime != b.BaseLocalMtime || r.ModifiedTime.UnixNano() != b.BaseRemoteMtime || r.ID != b.DriveFileID || r.Revision != b.DriveRevision:
		a.Kind, a.Reason = ActionConverge, "content unchanged"
	}
	return nil
}

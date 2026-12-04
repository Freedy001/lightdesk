package state

import (
	"path/filepath"
	"slices"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
)

// FolderNavigation tracks the directory hierarchy, per-folder photo counts,
// outline tree selection state, and drag-and-drop hit rectangles.
type FolderNavigation struct {
	Children      map[string][]string
	Counts        map[string]int
	Outline       ui.OutlineState[string]
	Row           int
	Selected      string
	PendingSelect string
	RowRects      map[string]ui.Rect
	DropTarget    string
	TabRect       ui.Rect
	Rename        *FolderRenameEdit
}

// NewFolderNavigation constructs a FolderNavigation rooted at root.
func NewFolderNavigation(root string, directories []string) *FolderNavigation {
	f := &FolderNavigation{
		Counts:   make(map[string]int),
		Row:      -1,
		RowRects: make(map[string]ui.Rect),
	}
	f.Outline.List.Selected = &f.Row
	f.Outline.Indent = 12
	if root != "" {
		f.Outline.Open.Add(root)
	}
	f.SetDirectories(root, directories)
	return f
}

// SetDirectories rebuilds the directory adjacency list beneath root.
func (f *FolderNavigation) SetDirectories(root string, directories []string) {
	f.Children = make(map[string][]string)
	for _, path := range directories {
		if path != root {
			parent := filepath.Dir(path)
			f.Children[parent] = append(f.Children[parent], path)
		}
	}
	f.Outline.Generation++
}

func (f *FolderNavigation) applyRename(root string, rename library.FolderRename) {
	dirs := f.AllFolders(root)
	for i, path := range dirs {
		updated := rename.Path(path)
		if updated != path && f.Outline.Open.Has(path) {
			f.Outline.Open.Remove(path)
			f.Outline.Open.Add(updated)
		}
		dirs[i] = updated
	}
	slices.Sort(dirs)
	f.SetDirectories(rename.Root, dirs)
	f.Selected = rename.Path(f.Selected)
	f.PendingSelect = f.Selected
	f.DropTarget = rename.Path(f.DropTarget)
}

// AddFolder registers a newly created directory beneath parent in sorted order.
func (f *FolderNavigation) AddFolder(parent, newPath string) {
	if f.Children == nil {
		f.Children = make(map[string][]string)
	}
	if f.Counts == nil {
		f.Counts = make(map[string]int)
	}
	kids := f.Children[parent]
	if !slices.Contains(kids, newPath) {
		kids = append(kids, newPath)
		slices.Sort(kids)
		f.Children[parent] = kids
	}
	if _, ok := f.Counts[newPath]; !ok {
		f.Counts[newPath] = 0
	}
	f.Outline.Open.Add(parent)
	f.Outline.Generation++
}

// RemoveFolder removes target and all of its descendant folders from the tree.
func (f *FolderNavigation) RemoveFolder(target string) {
	if target == "" {
		return
	}
	if f.Rename != nil && (f.Rename.Path == target || isSubpath(target, f.Rename.Path)) {
		f.Rename = nil
	}
	parent := filepath.Dir(target)
	if kids := f.Children[parent]; len(kids) > 0 {
		remaining := slices.DeleteFunc(kids, func(p string) bool { return p == target })
		if len(remaining) == 0 {
			delete(f.Children, parent)
			f.Outline.Open.Remove(parent)
		} else {
			f.Children[parent] = remaining
		}
	}
	var drop func(string)
	drop = func(dir string) {
		for _, child := range f.Children[dir] {
			drop(child)
		}
		delete(f.Children, dir)
		delete(f.Counts, dir)
		delete(f.RowRects, dir)
		f.Outline.Open.Remove(dir)
	}
	drop(target)
	if f.DropTarget == target {
		f.DropTarget = ""
	}
	f.Outline.Generation++
}

// CountSubtreePhotos returns the total number of photos in dir and all subfolders.
func (f *FolderNavigation) CountSubtreePhotos(dir string) int {
	if dir == "" {
		return 0
	}
	total := f.Counts[dir]
	for _, child := range f.Children[dir] {
		total += f.CountSubtreePhotos(child)
	}
	return total
}

// AllFolders returns all folders in pre-order traversal starting from root.
func (f *FolderNavigation) AllFolders(root string) []string {
	if root == "" {
		return nil
	}
	var out []string
	var walk func(string)
	walk = func(dir string) {
		out = append(out, dir)
		for _, child := range f.Children[dir] {
			walk(child)
		}
	}
	walk(root)
	return out
}

// SubtreeFolders returns dir and all descendant folder paths in pre-order.
func (f *FolderNavigation) SubtreeFolders(dir string) []string {
	return f.AllFolders(dir)
}

// ResetRowRects clears per-frame folder hit targets before rebuilding the tree.
func (f *FolderNavigation) ResetRowRects() {
	if f.RowRects == nil {
		f.RowRects = make(map[string]ui.Rect)
		return
	}
	clear(f.RowRects)
}

// RecordRowRect records the window-space bounds of a visible folder row.
func (f *FolderNavigation) RecordRowRect(path string, r ui.Rect) {
	if f.RowRects == nil {
		f.RowRects = make(map[string]ui.Rect)
	}
	f.RowRects[path] = r
}

// FolderAt returns the folder path whose sidebar row contains window point (x, y).
func (f *FolderNavigation) FolderAt(x, y float32) string {
	for path, r := range f.RowRects {
		if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return path
		}
	}
	return ""
}

func (a *Browser) HasSidebarFilter() bool {
	if a.SidebarTab == FoldersTab {
		return a.Folders.Selected != ""
	}
	return len(a.SelectedDates) > 0
}

func (a *Browser) ActiveFolder() string {
	if a.SidebarTab == FoldersTab {
		return a.Folders.Selected
	}
	return ""
}

func (a *Browser) ClearFolderFilter() {
	a.Folders.Outline.List.Choose(-1)
	a.Folders.Selected = ""
	a.ApplyFilters()
}

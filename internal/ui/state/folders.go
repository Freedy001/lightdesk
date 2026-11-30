package state

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

// FolderNavigation tracks the directory hierarchy, per-folder photo counts,
// and outline tree selection state.
type FolderNavigation struct {
	Children map[string][]string
	Counts   map[string]int
	Outline  ui.OutlineState[string]
	Row      int
	Selected string
}

// NewFolderNavigation constructs a FolderNavigation rooted at root.
func NewFolderNavigation(root string, directories []string) *FolderNavigation {
	f := &FolderNavigation{Counts: make(map[string]int), Row: -1}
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

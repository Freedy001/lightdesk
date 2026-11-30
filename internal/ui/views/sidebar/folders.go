package sidebar

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"path/filepath"
)

func folderTree(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	if a.Root == "" {
		ui.Box(c).Grow(1)
		return
	}
	f := a.Folders
	ui.Outline(c.Key("folders"), &f.Outline, []string{a.Root}, func(path string) []string {
		return f.Children[path]
	}, func(path string) {
		ui.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Tooltip(path).Children(func() {
			ui.Icon(c, icons.Folder).FontSize(13).TextColor(t.TextMuted)
			ui.Text(c, filepath.Base(path)).Grow(1).MinWidth(0).
				FontSize(12.5).SingleLine().TruncateMiddle()
			ui.Box(c).Padding(1.5, 6).Radius(999).Background(p.PillBg).Children(func() {
				ui.Text(c, fmt.Sprint(f.Counts[path])).FontSize(10.5).SingleLine()
			})
		})
	}).Grow(1).MinHeight(0).FillWidth().Label("文件夹列表").OnChange(func() {
		path := ""
		if f.Row >= 0 && f.Row < f.Outline.Rows() {
			path = f.Outline.Item(f.Row)
		}
		if f.Selected != path {
			f.Selected = path
			a.ApplyFilters()
		}
	})
}

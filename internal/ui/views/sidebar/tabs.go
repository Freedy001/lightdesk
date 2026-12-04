package sidebar

import (
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func Tabs(a *state.Browser, c *ui.Context, t *ui.Theme) {
	labels := [...]string{"拍摄时间", "文件夹"}
	const width = 72
	tabs := ui.TabsBase(c, &a.SidebarTab, len(labels))
	tabs.List.Label("照片浏览方式").OnChange(func() {
		a.CancelFolderRename()
		a.ApplyFilters()
	}).Children(func() {
		line := ui.Box(c.Key("underline")).Absolute().Bottom(0).Size(width-14, 2).
			Radius(1).Background(t.Accent).PassThrough().Transition(theme.SwitchMotion)
		for i, label := range labels {
			tab := tabs.Tab(i).Width(width).Padding(6, 0).Center().Label(label)
			if i == state.FoldersTab {
				tab.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					if a.Folders != nil {
						a.Folders.TabRect = r
					}
				})
			}
			text := t.TextMuted
			if i == a.SidebarTab || tab.Hovered() {
				text = t.Text
			}
			tab.Children(func() {
				ui.Text(c, label).FontSize(12.5).FontWeight(550).SingleLine().TextColor(text)
			})
		}
		line.Left(float32(a.SidebarTab*width + 7))
	})
}

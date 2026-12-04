package sidebar

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func dateList(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	ui.Scroll(c.Key("dates")).Grow(1).MinHeight(0).FillWidth().Gap(2).TrackScroll(&a.Gallery.Dates).Children(func() {
		month := ""
		for _, group := range a.Dates {
			if len(group.Date) != len("2006-01-02") {
				dateButton(a, c, t, p, group.Date, group.Date, group.Count)
				continue
			}
			if m := group.Date[:7]; m != month {
				month = m
				ui.Text(c.Key(month), strings.Replace(month, "-", " 年 ", 1)+" 月").
					FontSize(10.5).FontWeight(550).TextColor(p.InkFaint).Padding(8, 8, 3, 8)
			}
			dateButton(a, c, t, p, group.Date, group.Date[5:], group.Count)
		}
	})
}

func dateButton(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, date, label string, count int) {
	chosen := a.SelectedDates[date] || date == "" && !a.HasSidebarFilter()
	row := ui.Row(c.Key(date)).FillWidth().AlignItems(ui.Center).Gap(7).
		Padding(6, 9).Radius(8).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label(label).AccessSelected(chosen).Focusable()
	row.OnClick(func() {
		if date == "" && a.SidebarTab == state.FoldersTab {
			a.ClearFolderFilter()
		} else {
			a.SelectDate(date, row.ClickModifiers())
		}
	})
	if date != "" {
		row.ContextMenu(func(m *ui.Menu) {
			if a.SelectedDates[date] && len(a.SelectedDates) > 1 {
				if m.Item(fmt.Sprintf("导出所选 %d 个日期", len(a.SelectedDates))).Disabled(!a.CanQueueCopy()).Chosen() {
					a.ExportDates(a.SelectedDates)
				}
			}
			if m.Item("导出 " + date).Disabled(!a.CanQueueCopy()).Chosen() {
				a.ExportDates(map[string]bool{date: true})
			}
		})
	}
	bg := ui.Transparent
	textCol := p.InkSecondary
	if date == "" {
		textCol = t.Text
	}
	countText := p.InkFaint
	if chosen {
		bg = p.CobaltSoft
		textCol = p.Cobalt
		countText = p.Cobalt
	} else if row.Hovered() {
		bg = p.SurfaceHover
	}
	row.Background(bg).Transition(theme.ColorEase)

	row.Children(func() {
		if date == "" {
			icCol := t.TextMuted
			if chosen {
				icCol = p.Cobalt
			}
			ui.Icon(c, icons.Grid).FontSize(13).TextColor(icCol)
		}
		weight := 450
		if chosen || date == "" {
			weight = 600
		}
		ui.Text(c, label).Grow(1).FontSize(12.5).FontWeight(weight).TextColor(textCol).SingleLine()
		ui.Text(c, fmt.Sprint(count)).FontSize(11).FontWeight(500).TextColor(countText).
			ContentTransition(ui.ContentTransition{Numeric: true})
	})
}

func systemAlbums(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	btn := ui.ButtonBase(c).FillWidth().AlignItems(ui.Center).Gap(7).Padding(6, 9).Radius(8).
		Label("浏览相簿和收藏").Cursor(ui.CursorPointer).Disabled(a.SystemPhotos.Error != "").
		Background(p.SidebarCardBg).Border(1, p.Hairline)
	btn.Children(func() {
		ui.Icon(c, icons.Folder).FontSize(13).TextColor(t.TextMuted)
		label := "相簿 · " + a.SystemAlbumTitle()
		if a.SystemPhotos.Album == "" {
			label = "相簿与收藏"
		}
		ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().FontSize(12).FontWeight(550)
		ui.Icon(c, icons.ChevronUpDown).FontSize(12).TextColor(t.TextMuted)
	})
	btn.PopoverMenuButton(func(m *ui.Menu) {
		if m.Item("图库全部项目").Checked(a.SystemPhotos.Album == "").Chosen() {
			a.OpenSystemAlbum("")
		}
		for index, album := range a.SystemPhotos.Albums {
			if album.Favorite || index == 0 || a.SystemPhotos.Albums[index-1].Favorite {
				m.Separator()
			}
			if m.Item(album.Title).Checked(album.ID == a.SystemPhotos.Album).Chosen() {
				a.OpenSystemAlbum(album.ID)
			}
		}
	})
}

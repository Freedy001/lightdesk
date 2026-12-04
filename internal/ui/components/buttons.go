package components

import (
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/theme"
)

func TextActionButton(c *ui.Context, text, label string, col ui.Color, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Padding(2, 3).Radius(5).Cursor(ui.CursorPointer).Shrink(0).
		Disabled(disabled).Label(label).OnClick(onClick)
	fg := col
	if disabled {
		fg = col.Alpha(0.45)
	}
	btn.Children(func() {
		ui.Text(c, text).FontSize(11.5).FontWeight(550).TextColor(fg).SingleLine()
	})
}

func SubtleButton(c *ui.Context, st SheetStyle, label string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Height(30).Padding(0, 12).Radius(8).Center().Shrink(0).
		Cursor(ui.CursorPointer).Disabled(disabled).Label(label).OnClick(onClick)
	bg := st.Surface
	fg := st.TextSecondary
	bdr := st.BorderStrong
	if disabled {
		bg = st.SurfaceMuted
		fg = st.TextFaint
		bdr = st.Divider
	} else if btn.Hovered() {
		bg = st.HoverBg
		fg = st.TextPrimary
	}
	btn.Background(bg).Border(1, bdr).Transition(theme.ColorEase).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
	})
}

func PrimarySquareButton(c *ui.Context, st SheetStyle, label string, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c).Height(34).Padding(0, 16).Radius(8).Center().Shrink(0).
		Cursor(ui.CursorPointer).Disabled(disabled).Label(label).OnClick(onClick)
	bg := st.Cobalt
	fg := ui.Hex("#FFFFFF")
	if disabled {
		bg = st.SurfaceMuted
		fg = st.TextFaint
	} else if btn.Hovered() {
		bg = st.CobaltHover
	}
	btn.Background(bg).Transition(theme.ColorEase).Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}

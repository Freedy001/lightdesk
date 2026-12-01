package statusbar

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

// View renders the bottom-right content-hugging Liquid Glass pill:
// - During active copy queue: compact copy progress, speed, remaining time, and cancel button.
// - When photos are selected: strictly selected count and total file size, sized to fit the copy.
// - When idle with a finished copy result: compact "查看复制结果" pill with dismiss button.
// - Otherwise hidden completely.
func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	if a.CopyQueue != nil {
		copyQueuePill(a, c, t, p)
		return
	}
	n := len(a.Selected)
	if n > 0 {
		selectionLoupePill(a, c, t, p, n)
	}
	if a.CopyResult != "" {
		bottom := float32(16)
		if n > 0 {
			bottom = 60
		}
		copyResultPill(a, c, t, p, bottom)
	}
}

func selectionLoupePill(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, n int) {
	ui.Row(c.Key("selection-loupe")).Absolute().Right(20).Bottom(16).
		Padding(8, 15).Radius(999).AlignItems(ui.Center).Gap(10).
		Material(glass.Glass{Tint: p.GlassTint}).
		Border(1, p.GlassBorder).
		Shadow(0, 8, 26, 0, p.CardShadow).
		Role(ui.RoleStatus).Label("当前所选").
		Children(func() {
			ui.Box(c).Size(6.5, 6.5).Radius(999).Shrink(0).Background(p.Cobalt)
			ui.Text(c, fmt.Sprintf("已选 %d 张", n)).
				FontSize(12.5).FontWeight(600).TextColor(t.Text).SingleLine().Shrink(0).
				ContentTransition(ui.ContentTransition{Numeric: true})
			if !a.SystemPhotos.Active {
				ui.Box(c).Size(1, 12).Shrink(0).Background(p.HairlineStrong)
				ui.Text(c, format.Bytes(a.SelectedBytes)).
					FontSize(12.5).FontWeight(500).TextColor(p.InkSecondary).SingleLine().Shrink(0).
					ContentTransition(ui.ContentTransition{Numeric: true})
			}
		})
}

func copyQueuePill(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	width, _ := c.Size()
	compact := width < 1040
	q := a.CopyQueue
	done := q.Settled + q.Progress.Done
	fraction := float64(done) / float64(max(1, q.Total))
	if q.TotalBytes > 0 {
		fraction = float64(q.SettledBytes+q.Progress.BytesDone) / float64(q.TotalBytes)
	}
	label := fmt.Sprintf("复制 · %d / %d 张", done, q.Total)
	barWidth := float32(84)
	if compact {
		label = fmt.Sprintf("%d/%d 张", done, q.Total)
		barWidth = 48
	}
	if a.Stopping {
		label = "正在取消复制…"
	}

	ui.Row(c.Key("copy-loupe")).Absolute().Right(20).Bottom(16).
		Padding(7, 13).Radius(999).AlignItems(ui.Center).Gap(8).
		Material(glass.Glass{Tint: p.GlassTint}).
		Border(1, p.GlassBorder).
		Shadow(0, 8, 26, 0, p.CardShadow).
		Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(550).TextColor(t.Text).Role(ui.RoleStatus).
				SingleLine().Shrink(0).Tooltip(q.Progress.Name)
			ui.Progress(c, min(1, max(0, fraction))).Width(barWidth).Shrink(0)
			if !a.Stopping {
				now := c.Now()
				ui.Text(c, q.TransferSpeed(now)).FontSize(11.5).TextColor(p.InkSecondary).SingleLine().Shrink(0).
					Tooltip("最近两秒的有效传输速度")
				ui.Text(c, q.RemainingTime(now)).FontSize(11.5).TextColor(p.InkSecondary).SingleLine().Shrink(0)
				c.After(500 * time.Millisecond)
			}
			ui.Button(c, "取消复制").Padding(4, 9).Radius(999).Shrink(0).Disabled(a.Stopping).OnClick(a.CancelTask)
		})
}

func copyResultPill(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, bottom float32) {
	ui.Row(c.Key("copy-result-loupe")).Absolute().Right(20).Bottom(bottom).
		Padding(6, 12).Radius(999).AlignItems(ui.Center).Gap(8).
		Material(glass.Glass{Tint: p.GlassTint}).
		Border(1, p.GlassBorder).
		Shadow(0, 8, 26, 0, p.CardShadow).
		Children(func() {
			btn := ui.ButtonBase(c).Padding(2, 6).Radius(999).Cursor(ui.CursorPointer).Shrink(0).
				Label("查看复制结果").OnClick(func() { a.ResultsOpen = true })
			btn.Children(func() {
				ui.Text(c, "查看复制结果").FontSize(12).FontWeight(550).TextColor(p.Cobalt).SingleLine()
			})
			dismiss := ui.ButtonBase(c).Size(20, 20).Radius(999).Center().Cursor(ui.CursorPointer).Shrink(0).
				Label("关闭复制结果提示").OnClick(func() { a.CopyResult = "" })
			if dismiss.Hovered() {
				dismiss.Background(p.SurfaceHover)
			}
			dismiss.Children(func() {
				ui.Icon(c, icons.Close).FontSize(11).TextColor(t.TextMuted)
			})
		})
}

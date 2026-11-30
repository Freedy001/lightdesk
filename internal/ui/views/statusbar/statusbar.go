package statusbar

import (
	"fmt"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"math"
	"time"
)

func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	width, _ := c.Size()
	compact := width < 1040
	dockPadV, dockPadH, gap := float32(7), float32(14), float32(8)
	sideInset := float32(16)
	if compact {
		dockPadV, dockPadH, gap, sideInset = 6, 10, 6, 10
	}
	ui.Row(c).Absolute().Bottom(12).Left(sideInset).Right(sideInset).
		Padding(dockPadV, dockPadH).Radius(18).AlignItems(ui.Center).Gap(gap).
		Material(glass.Glass{Tint: p.GlassTint}).Children(func() {
		// Left side: subtle clickable destination path once chosen, or flexible spacer so status sits flush right
		if a.Destination != "" {
			destRow := ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).
				Tooltip("复制目标（点击更改）：" + a.Destination)
			if a.Task == "" && !a.Picking {
				destRow.Cursor(ui.CursorPointer).OnClick(func() { a.PickFolder(false, nil) })
			}
			destRow.Children(func() {
				ui.Icon(c, icons.Folder).FontSize(12).TextColor(t.TextMuted)
				ui.Text(c, a.Destination).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().
					FontSize(11.5).TextColor(t.TextMuted)
			})
		} else {
			ui.Box(c).Grow(1)
		}

		// Right side: aligned flush to the right edge of the floating dock
		if a.CopyQueue != nil {
			copyProgress(a, c, compact)
			return
		}
		status := "准备就绪"
		if n := len(a.Selected); n > 0 {
			status = fmt.Sprintf("已选择 %d 张 · %s", n, format.Bytes(a.SelectedBytes))
		}
		ui.Text(c, status).FontSize(11.5).TextColor(t.TextMuted).SingleLine().Shrink(0).
			ContentTransition(ui.ContentTransition{Numeric: true})
		if a.Task != "" {
			taskProgress(a, c)
			ui.Button(c, "取消任务").Padding(4, 9).Radius(10).Shrink(0).Disabled(a.Stopping).OnClick(a.CancelTask)
		} else {
			if a.Status != "" {
				ui.Text(c, "·").FontSize(11.5).TextColor(t.TextMuted).Shrink(0)
				ui.Text(c, a.Status).Shrink(1).MinWidth(0).SingleLine().TruncateMiddle().FontSize(11.5).
					Role(ui.RoleStatus).Tooltip(a.Status)
			}
			if a.CopyResult != "" {
				ui.Button(c, "查看复制结果").Padding(4, 9).Radius(10).Shrink(0).
					OnClick(func() { a.ResultsOpen = true })
			}
		}
	})
}

func copyProgress(a *state.Browser, c *ui.Context, compact bool) {
	q := a.CopyQueue
	done := q.Settled + q.Progress.Done
	fraction := float64(done) / float64(q.Total)
	if q.TotalBytes > 0 {
		fraction = float64(q.SettledBytes+q.Progress.BytesDone) / float64(q.TotalBytes)
	}
	label := fmt.Sprintf("复制 · %d / %d 张", done, q.Total)
	barWidth := float32(92)
	if compact {
		label = fmt.Sprintf("%d/%d 张", done, q.Total)
		barWidth = 42
	}
	if a.Stopping {
		label = "正在取消复制…"
	}
	ui.Text(c, label).FontSize(11.5).Role(ui.RoleStatus).SingleLine().Shrink(0).Tooltip(q.Progress.Name)
	ui.Progress(c, min(1, fraction)).Width(barWidth).Shrink(0)
	if !a.Stopping {
		now := c.Now()
		ui.Text(c, q.TransferSpeed(now)).FontSize(11.5).SingleLine().Shrink(0).
			Tooltip("最近两秒的有效传输速度")
		ui.Text(c, q.RemainingTime(now)).FontSize(11.5).SingleLine().Shrink(0)
		c.After(500 * time.Millisecond)
	}
	ui.Button(c, "取消复制").Padding(4, 8).Radius(10).Disabled(a.Stopping).OnClick(a.CancelTask)
}

func taskProgress(a *state.Browser, c *ui.Context) {
	p := a.Progress
	if p.Total > 0 {
		ui.Progress(c, math.Min(1, float64(p.Done)/float64(p.Total))).Width(80)
	} else {
		ui.Spinner(c).Size(14, 14)
	}
	label := p.Phase + "…"
	if a.Stopping {
		label = "正在取消…"
	} else if p.Total > 0 {
		label = fmt.Sprintf("%s · %d / %d", p.Phase, p.Done, p.Total)
	} else if p.Done > 0 {
		label = fmt.Sprintf("%s · %d", p.Phase, p.Done)
	}
	ui.Text(c, label).FontSize(11.5).SingleLine().Tooltip(p.Name).Role(ui.RoleStatus)
}

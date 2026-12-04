package statusbar

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

var (
	loupeExpandSpring = ui.Animation{
		Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.06},
	}
	loupeMorphMotion = ui.ElementTransition{
		Position:  true,
		Size:      true,
		Animation: &loupeExpandSpring,
	}
	clipboardLoupeMotion = ui.ElementTransition{
		Position:     true,
		Size:         true,
		Animation:    &loupeExpandSpring,
		Enter:        &ui.Motion{XPercent: 100},
		Exit:         &ui.Motion{XPercent: 100},
		ExitDuration: 240 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
	clipboardContentMotion = ui.ElementTransition{
		Duration:     200 * time.Millisecond,
		Ease:         ui.EaseOut,
		Enter:        &ui.Motion{X: 28},
		Exit:         &ui.Motion{X: 32},
		ExitDuration: 180 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
	selectionContentMotion = ui.ElementTransition{
		AfterExits:   true,
		Duration:     160 * time.Millisecond,
		Ease:         ui.EaseOut,
		Enter:        &ui.Motion{X: -12},
		Exit:         &ui.Motion{X: 12},
		ExitDuration: 100 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
)

// View renders copy progress or the current selection and any copy failures.
func View(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	n := len(a.Selected)
	showCopy := a.CopyQueue != nil
	showSelection := !showCopy && (n > 0 || a.CopyFailures > 0)
	// Keep the status pill inside a stable parent so expand/retract and enter/exit transitions run smoothly.
	ui.Box(c.Key("statusbar")).Absolute().Fill().PassThrough().Children(func() {
		if !showCopy && !showSelection {
			return
		}
		clipboard := showCopy && a.CopyQueue.Clipboard
		pill := ui.Row(c.Key("status-loupe")).Absolute().Right(20).Bottom(16).
			MinHeight(36).Padding(6, 14).Radius(999).AlignItems(ui.Center).Clip().
			Material(glass.Glass{Tint: p.GlassTint}).
			Border(1, p.GlassBorder).
			Shadow(0, 8, 26, 0, p.CardShadow)
		if showSelection {
			pill.Justify(ui.End).Role(ui.RoleStatus).Label("当前所选").Transition(loupeMorphMotion)
		} else if clipboard {
			pill.Justify(ui.Start).Transition(clipboardLoupeMotion)
		} else {
			pill.Justify(ui.Start)
		}
		pill.Children(func() {
			if showCopy {
				copyQueueContent(a, c, t, p)
				return
			}
			selectionLoupeContent(a, c, t, p, n)
		})
	})
}

func selectionLoupeContent(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, n int) {
	ui.Row(c.Key("selection-content")).AlignItems(ui.Center).Gap(10).Shrink(0).
		Transition(selectionContentMotion).
		Children(func() {
			ui.Box(c).Size(6.5, 6.5).Radius(999).Shrink(0).Background(p.Cobalt)
			ui.Text(c, fmt.Sprintf("已选 %d 张", n)).
				FontSize(12.5).FontWeight(600).TextColor(t.Text).SingleLine().Shrink(0).
				ContentTransition(ui.ContentTransition{Numeric: true})
			if a.CopyFailures > 0 {
				ui.Box(c).Size(1, 12).Shrink(0).Background(p.HairlineStrong)
				ui.Text(c, fmt.Sprintf("复制失败 %d 张", a.CopyFailures)).
					FontSize(12.5).FontWeight(500).TextColor(t.Danger).SingleLine().Shrink(0)
			}
			if n > 0 && a.SourceCaps().HasFileSizes {
				ui.Box(c).Size(1, 12).Shrink(0).Background(p.HairlineStrong)
				ui.Text(c, format.Bytes(a.SelectedBytes)).
					FontSize(12.5).FontWeight(500).TextColor(p.InkSecondary).SingleLine().Shrink(0).
					ContentTransition(ui.ContentTransition{Numeric: true})
			}
		})
}

func copyQueueContent(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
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
	key := "copy-content"
	if compact {
		label = fmt.Sprintf("%d/%d 张", done, q.Total)
		barWidth = 48
	}
	if q.Clipboard {
		label = fmt.Sprintf("准备剪贴板 · %d/%d 张", done, q.Total)
		key = "clipboard-copy-content"
	}
	if a.Stopping {
		label = "正在取消复制…"
	}

	row := ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(8).Shrink(0)
	if q.Clipboard {
		row.Transition(clipboardContentMotion)
	}
	row.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(550).TextColor(t.Text).Role(ui.RoleStatus).
			SingleLine().Shrink(0).Tooltip(q.Progress.Name)
		ui.Progress(c, min(1, max(0, fraction))).Width(barWidth).Shrink(0)
		if !a.Stopping {
			now := c.Now()
			ui.Text(c, q.TransferSpeed(now)).FontSize(11.5).TextColor(p.InkSecondary).SingleLine().Shrink(0).
				Tooltip("最近两秒的有效传输速度")
			if q.TotalBytes > 0 {
				ui.Text(c, q.RemainingTime(now)).FontSize(11.5).TextColor(p.InkSecondary).SingleLine().Shrink(0)
			}
			c.After(500 * time.Millisecond)
		}
		ui.Button(c, "取消复制").Padding(4, 9).Radius(999).Shrink(0).Disabled(a.Stopping).OnClick(a.CancelTask)
	})
}

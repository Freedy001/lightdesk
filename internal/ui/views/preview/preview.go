package preview

import (
	"fmt"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func Dialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	if !a.Preview.Open {
		return
	}
	w, h := c.Size()
	hudTint := ui.RGBA(255, 255, 255, 0.78)
	if p.Dark {
		hudTint = ui.RGBA(28, 28, 30, 0.48)
	}
	dialog := ui.DialogBase(c, &a.Preview.Open, func(back, panel ui.Element) {
		photo := a.Photos[a.Preview.Photo]
		back.Material(glass.Blur{Radius: 16}).Background(p.Scrim)

		// Spring scale & fade entrance for the cinema lightbox
		entered := ui.Local(panel, "preview-entered", func() bool { return false })
		pose := ui.Pose{}
		if !*entered {
			pose, *entered = ui.Pose{Scale: 0.96, Fade: 1}, true
			c.Invalidate()
		}
		panel.Size(w-56, h-52).Radius(20).Clip().
			Background(p.PhotoBg).
			Border(1, t.Border).
			Shadow(0, 24, 60, 0, ui.RGBA(0, 0, 0, 0.65)).
			AnimatePose(pose, ui.Snappy).
			Label("照片预览")

		// Full-bleed cinema stage inside modal with floating Liquid Glass top & bottom HUDs
		ui.Box(c).Fill().Children(func() {
			// Photo viewer stage extends gently behind the Clear Liquid Glass HUDs for real optical refraction
			ui.Box(c).Absolute().Fill().Padding(28, 22, 32, 22).Center().Children(func() {
				switch {
				case a.Preview.Image != nil:
					img := ui.Image(c.Key(photo.ID), a.Preview.Image).Fill().Fit(ui.Contain).Label(photo.Name).
						ContentTransition(ui.ContentTransition{})
					shown := ui.Local(img, "img-shown", func() bool { return false })
					imgPose := ui.Pose{}
					if !*shown {
						dx := float32(0)
						if a.Preview.Dir > 0 {
							dx = 18
						} else if a.Preview.Dir < 0 {
							dx = -18
						}
						imgPose, *shown = ui.Pose{X: dx, Scale: 0.985, Fade: 0.6}, true
						c.Invalidate()
					}
					img.AnimatePose(imgPose, ui.Snappy)
				case a.Preview.Failed:
					ui.Text(c, "无法生成预览").TextColor(t.TextMuted)
				default:
					ui.Spinner(c).Label("正在加载预览")
				}
			})

			// Floating top Liquid Glass HUD
			ui.Row(c).Absolute().Top(14).Left(16).Right(16).Padding(8, 14).Radius(18).
				AlignItems(ui.Center).Gap(10).
				Material(glass.Glass{Style: glass.Clear, Tint: hudTint}).
				Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, photo.Name).FontSize(15).FontWeight(600).TextColor(t.Text).SingleLine().
							ContentTransition(ui.ContentTransition{Morph: true})
						ui.Text(c, fmt.Sprintf("%s · %s · %s · %s", photo.Taken, photo.DateSource, photo.Kind, format.Bytes(photo.Size))).
							SingleLine().FontSize(11.5).TextColor(t.TextMuted)
					})
					closeBtn := ui.ButtonBase(c).Padding(6, 12).Radius(999).AlignItems(ui.Center).Gap(5).
						Cursor(ui.CursorPointer).Label("关闭预览").
						Material(glass.Glass{Style: glass.Clear, Tint: p.PillBg, Interactive: true}).
						OnClick(a.ClosePreview)
					closeBtn.Children(func() {
						ui.Icon(c, icons.Close).FontSize(12).TextColor(t.Text)
						ui.Text(c, "关闭预览").FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine()
					})
				})

			// Floating bottom Liquid Glass HUD (merged glass navigation + selection pill)
			ui.Row(c).Absolute().Bottom(14).Left(16).Right(16).AlignItems(ui.Center).PassThrough().Children(func() {
				// Merged glass navigation group
				nav := glass.NewGroup(c)
				nav.Style = glass.Clear
				nav.Tint = hudTint
				nav.Radius = 18
				nav.Gap(6).AlignItems(ui.Center).Children(func() {
					prevDis := a.Preview.At <= 0
					prev := ui.ButtonBase(c).Padding(7, 13).Radius(18).AlignItems(ui.Center).Gap(4).
						Cursor(ui.CursorPointer).Disabled(prevDis).Label("‹ 上一张").
						OnClick(func() { a.StepPreview(-1) })
					prev.Children(func() {
						ui.Text(c, "‹ 上一张").FontSize(12.5).FontWeight(500).TextColor(t.Text).SingleLine()
					})
					nav.Pane(prev)

					if a.Preview.At >= 0 {
						counter := ui.Box(c).Padding(7, 12).Radius(18).Center().Children(func() {
							ui.Text(c, fmt.Sprintf("%d / %d", a.Preview.At+1, len(a.Filtered))).
								FontSize(12).FontWeight(600).TextColor(t.Text).
								ContentTransition(ui.ContentTransition{Numeric: true})
						})
						nav.Pane(counter)
					}

					nextDis := a.Preview.At < 0 || a.Preview.At+1 >= len(a.Filtered)
					next := ui.ButtonBase(c).Padding(7, 13).Radius(18).AlignItems(ui.Center).Gap(4).
						Cursor(ui.CursorPointer).Disabled(nextDis).Label("下一张 ›").
						OnClick(func() { a.StepPreview(1) })
					next.Children(func() {
						ui.Text(c, "下一张 ›").FontSize(12.5).FontWeight(500).TextColor(t.Text).SingleLine()
					})
					nav.Pane(next)
				})

				ui.Box(c).Grow(1).PassThrough()

				// Interactive selection toggle pill
				selected := a.IsSelected(a.Preview.Photo)
				selLabel := "选择这张照片"
				selTint, selText := hudTint, t.Text
				if selected {
					selLabel = "取消选择这张"
					selTint, selText = p.GlassAccent, p.GlassText
				}
				selBtn := ui.ButtonBase(c).Padding(8, 16).Radius(999).AlignItems(ui.Center).Gap(6).
					Cursor(ui.CursorPointer).Label(selLabel).
					Material(glass.Glass{Style: glass.Clear, Tint: selTint, Interactive: true}).
					OnClick(func() { a.SetSelected(a.Preview.Photo, !a.IsSelected(a.Preview.Photo)) })
				selBtn.Children(func() {
					ui.Icon(c, icons.Check).FontSize(13).TextColor(selText)
					ui.Text(c, selLabel).FontSize(12.5).FontWeight(600).TextColor(selText).SingleLine()
				})
			})
		})

		c.OnWindowShortcut(0, ui.KeyLeft, func() { a.StepPreview(-1) })
		c.OnWindowShortcut(0, ui.KeyRight, func() { a.StepPreview(1) })
	})
	if dialog.Dismissed() {
		a.ClosePreview()
	}
}

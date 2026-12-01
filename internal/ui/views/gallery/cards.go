package gallery

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func folderMenuLabel(root, dir string) string {
	if dir == root {
		return filepath.Base(root) + "（根目录）"
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return filepath.Base(dir)
	}
	return rel
}

func shimmerGradient(base, hi ui.Color, phase float32) ui.LinearGradient {
	center := -0.35 + phase*1.70
	left := max(float32(0), min(float32(1), center-0.28))
	mid := max(float32(0), min(float32(1), center))
	right := max(float32(0), min(float32(1), center+0.28))
	return ui.LinearGradient{
		Angle: 115,
		Oklab: true,
		Stops: []ui.GradientStop{
			{Color: base, At: 0},
			{Color: base, At: left},
			{Color: hi, At: mid},
			{Color: base, At: right},
			{Color: base, At: 1},
		},
	}
}

func placeholderCard(c *ui.Context, p theme.Palette, bounds ui.Rect) {
	card := ui.Column(c).Absolute().Left(bounds.X).Top(bounds.Y).Size(bounds.W, bounds.H).
		Padding(7).Gap(7).Radius(14).Background(p.CardBg).Border(1, p.CardBorder).
		Shadow(0, 2, 10, 0, p.CardShadow).
		AccessHidden(true)
	phase := card.Loop("shimmer", 1350*time.Millisecond, ui.Linear)
	grad := shimmerGradient(p.ShimmerBase, p.ShimmerHi, phase)
	card.Children(func() {
		ui.Box(c).FillWidth().Grow(1).Radius(9).LinearGradient(grad)
		ui.Box(c).WidthPercent(56).Height(10).Radius(5).LinearGradient(grad)
		ui.Box(c).WidthPercent(38).Height(8).Radius(4).Background(p.ShimmerBase)
	})
}

func photoCard(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, pos int, bounds ui.Rect) {
	i := a.Filtered[pos]
	photo := a.Photos[i]
	selected := a.IsSelected(i)

	card := ui.Column(c.Key(photo.ID)).Absolute().Left(bounds.X).Top(bounds.Y).
		Size(bounds.W, bounds.H).Padding(7).Gap(6).Radius(14).Clip().
		Cursor(ui.CursorPointer).
		Role(ui.RoleListItem).Label(photo.Name).PositionInSet(pos+1, len(a.Filtered)).
		AccessSelected(selected).
		OnClick(func() { a.SelectPhoto(pos, 0) })
	card.ContextMenu(func(m *ui.Menu) {
		if !a.IsSelected(i) {
			a.SelectPhoto(pos, 0)
		}
		n := len(a.Selected)
		copyLabel := "复制"
		deleteLabel := "删除"
		if n > 1 {
			copyLabel = fmt.Sprintf("复制 (%d 张)", n)
			deleteLabel = fmt.Sprintf("删除 (%d 张)", n)
		}
		openLabel := "预览照片"
		if photo.IsVideo() {
			openLabel = "播放视频"
		}
		if m.Item(openLabel).Chosen() {
			a.Preview.Dir = 0
			a.OpenPreview(i, pos)
		}
		if photo.AssetID != "" {
			if item, ready := a.Thumbnails.Lookup(photo.ID); ready && item.Bitmap == nil {
				if m.Item("重试缩略图").Chosen() {
					a.Thumbnails.Retry(photo.ID)
				}
			}
			return
		}
		m.Separator()
		if m.Item(copyLabel).Shortcut(ui.Cmd, ui.KeyC).Disabled(n == 0).Chosen() {
			a.CopySelectionToClipboard(c)
		}
		pasteLabel := "粘贴"
		if folder := a.ActiveFolder(); folder != "" {
			pasteLabel = "粘贴到 " + filepath.Base(folder)
		}
		if m.Item(pasteLabel).Shortcut(ui.Cmd, ui.KeyV).Disabled(!a.CanImportToFolder()).Chosen() {
			a.PasteFromClipboard(c)
		}
		if folders := a.Folders.AllFolders(a.Root); len(folders) > 0 && n > 0 {
			busy := a.Task != "" || a.Picking
			m.Submenu("移动到文件夹", func(sub *ui.Menu) {
				for _, dir := range folders {
					label := folderMenuLabel(a.Root, dir)
					if sub.Item(label).Disabled(busy || dir == a.ActiveFolder()).Chosen() {
						a.MoveSelectedToFolder(dir)
					}
				}
			}).Disabled(busy)
			m.Submenu("复制到文件夹", func(sub *ui.Menu) {
				for _, dir := range folders {
					label := folderMenuLabel(a.Root, dir)
					if sub.Item(label).Disabled(busy).Chosen() {
						a.CopySelectedToFolder(dir)
					}
				}
			}).Disabled(busy)
		}
		if m.Item("复制到目标文件夹…").Disabled(n == 0 || !a.CanQueueCopy()).Chosen() {
			a.CopySelected()
		}
		m.Separator()
		if m.Item(deleteLabel).Danger().Shortcut(ui.Cmd, ui.KeyBackspace).Disabled(n == 0 || a.Task != "" || a.Picking).Chosen() {
			a.DeleteSelected()
		}
	})

	hovered := card.Hovered() && a.Gallery.Drag == nil
	bg, border := p.CardBg, p.CardBorder
	borderW := float32(1)
	if hovered {
		bg, border = p.CardHoverBg, p.CardHoverBdr
		card.Shadow(0, 10, 24, 0, p.CardHoverShd)
	} else {
		card.Shadow(0, 2, 10, 0, p.CardShadow)
	}
	if selected {
		border, borderW = t.Accent, 2
	}
	card.Background(bg).Border(borderW, border).
		InsetShadow(0, 1, 0, 0, p.CardInsetHi).
		Transition(theme.ColorEase)

	// Silky GPU-only spring lift on hover (suppressed while dragging state.Marquee)
	pose := ui.Pose{}
	if hovered {
		pose = ui.Pose{Y: -3, Scale: 1.012}
	}
	card.AnimatePose(pose, ui.Snappy)
	if selected && a.Gallery.Drag != nil && a.Gallery.Drag.Transferring {
		card.Opacity(0.42)
	}

	card.Children(func() {
		// Photo thumbnail frame
		item, ready := a.Thumbnails.Lookup(photo.ID)
		thumbBox := ui.Box(c).FillWidth().Grow(1).MinHeight(0).Center().Clip().Radius(9)
		fadeState := ui.Local(thumbBox, "thumb-fade", func() uint8 {
			if ready {
				return 0 // Already decoded in RAM when card enters viewport: render immediately.
			}
			return 1 // Entered as placeholder: fade in smoothly once decoded.
		})
		switch {
		case item.Bitmap != nil:
			thumbBox.Background(p.PhotoBg)
		case ready:
			thumbBox.Background(p.ShimmerBase)
		default:
			phase := thumbBox.Loop("thumb-shimmer", 1350*time.Millisecond, ui.Linear)
			thumbBox.LinearGradient(shimmerGradient(p.ShimmerBase, p.ShimmerHi, phase))
		}
		thumbBox.Children(func() {
			if item.Bitmap != nil {
				img := ui.Image(c, item.Bitmap).Fill().Fit(ui.Contain)
				switch *fadeState {
				case 1:
					*fadeState = 2
					img.AnimatePose(ui.Pose{Scale: 0.97, Fade: 0.65}, ui.Smooth)
					c.Invalidate()
				case 2:
					img.AnimatePose(ui.Pose{}, ui.Smooth)
				}
			} else if ready && photo.AssetID != "" {
				ui.Button(c, "重试缩略图").FontSize(11).OnClick(func() { a.Thumbnails.Retry(photo.ID) })
			} else if ready {
				ui.Text(c, "无可用预览").FontSize(11.5).TextColor(t.TextMuted)
			} else {
				// Subtle theme-matched loading emblem breathing over the light/dark shimmer wave
				pulse := thumbBox.Loop("thumb-pulse", 1350*time.Millisecond, ui.EaseInOut)
				alpha := float32(0.22 + 0.24*(1-absFloat32(1-2*pulse)))
				emblemCol := ui.RGBA(100, 116, 139, alpha)
				if p.Dark {
					emblemCol = ui.RGBA(203, 213, 225, alpha*0.85)
				}
				ui.Icon(c, icons.Mountain).FontSize(22).TextColor(emblemCol)
			}
			if photo.IsVideo() {
				ui.Row(c).Absolute().Right(5).Bottom(5).Gap(4).AlignItems(ui.Center).
					Padding(3, 5).Radius(5).Background(ui.RGBA(0, 0, 0, 0.72)).PassThrough().Children(func() {
					ui.Icon(c, icons.Play).FontSize(10).TextColor(ui.Hex("#FFFFFF"))
					ui.Text(c, format.Duration(photo.Duration)).FontSize(10).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
			}
		})

		// Card metadata footer
		ui.Column(c).FillWidth().Gap(2).Padding(0, 2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, photo.Name).Grow(1).MinWidth(0).FontSize(12.5).FontWeight(600).SingleLine()
				kindBg, kindFg := p.PillBg, p.PillText
				switch photo.Kind {
				case "RAW":
					kindBg, kindFg = p.RawBg, p.RawText
				case "JPEG":
					kindBg, kindFg = p.JpegBg, p.JpegText
				}
				ui.Box(c).Padding(1.5, 5.5).Radius(5).Background(kindBg).Children(func() {
					ui.Text(c, photo.Kind).FontSize(9.5).Bold().TextColor(kindFg)
				})
			})
			taken := photo.Taken[:min(16, len(photo.Taken))]
			if photo.DateSource == "文件修改时间" {
				taken += " *"
			}
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, taken).Grow(1).MinWidth(0).SingleLine().FontSize(10.5).TextColor(t.TextMuted)
				if photo.AssetID == "" {
					ui.Text(c, format.Bytes(photo.Size)).FontSize(10.5).TextColor(t.TextMuted)
				}
			})
		})
	})
}

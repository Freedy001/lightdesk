package gallery

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

const (
	cardPadding         = 4
	cardGap             = 4
	cardRadius          = 12
	thumbnailRadius     = 8
	squareTileRadius    = 4
	metadataSidePadding = 3
)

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

func placeholderCard(c *ui.Context, p theme.Palette, bounds ui.Rect, square bool) {
	card := ui.Column(c).Absolute().Left(bounds.X).Top(bounds.Y).Size(bounds.W, bounds.H).
		AccessHidden(true)
	phase := card.Loop("shimmer", 1350*time.Millisecond, ui.Linear)
	grad := shimmerGradient(p.ShimmerBase, p.ShimmerHi, phase)
	if square {
		card.Radius(squareTileRadius).LinearGradient(grad).Center().Children(func() {
			icons.Logo(c, 24).Opacity(0.55)
		})
		return
	}
	card.Padding(cardPadding).Gap(cardGap).Radius(cardRadius).Background(p.CardBg).Border(1, p.CardBorder).
		Shadow(0, 2, 10, 0, p.CardShadow)
	card.Children(func() {
		ui.Box(c).FillWidth().Grow(1).Radius(thumbnailRadius).LinearGradient(grad).Center().Children(func() {
			icons.Logo(c, 24).Opacity(0.55)
		})
		ui.Box(c).WidthPercent(74).Height(14).Margin(state.GalleryMetadataVerticalPadding, metadataSidePadding).
			Radius(4).LinearGradient(grad)
	})
}

func photoCard(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, pos int, bounds ui.Rect) {
	i := a.Filtered[pos]
	photo := a.Photos[i]
	selected := a.IsSelected(i)
	square := a.Gallery.CompactSquares
	taken := photo.Taken[:min(16, len(photo.Taken))]
	if photo.DateSource == "文件修改时间" {
		taken += " *"
	}
	size := ""
	if photo.AssetID == "" {
		size = format.Bytes(photo.Size)
	}
	shortMetadata := bounds.W < 164

	card := ui.Column(c.Key(photo.ID)).Absolute().Left(bounds.X).Top(bounds.Y).
		Size(bounds.W, bounds.H).Clip().
		Cursor(ui.CursorPointer).
		Role(ui.RoleListItem).Label(photo.Name).PositionInSet(pos+1, len(a.Filtered)).
		AccessSelected(selected).
		OnClick(func() { a.SelectPhoto(pos, 0) })
	if square || shortMetadata {
		var info []string
		for _, field := range []string{taken, size, photo.Kind} {
			if field != "" {
				info = append(info, field)
			}
		}
		card.Tooltip(strings.Join(info, " · "))
	}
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
	fit, thumbRadius := ui.Contain, float32(thumbnailRadius)
	if square {
		fit, thumbRadius = ui.Cover, 0
		card.Radius(squareTileRadius)
		if hovered || selected {
			card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				if hovered {
					painter.Fill(r, p.SurfaceHover, squareTileRadius)
				}
				if selected {
					painter.Stroke(r, t.Accent, squareTileRadius, 2)
				}
			})
		}
	} else {
		card.Padding(cardPadding).Gap(cardGap).Radius(cardRadius)
		bg, border := p.CardBg, p.CardBorder
		borderW := float32(1)
		pose := ui.Pose{}
		if hovered {
			bg, border = p.CardHoverBg, p.CardHoverBdr
			card.Shadow(0, 10, 24, 0, p.CardHoverShd)
			pose = ui.Pose{Y: -3, Scale: 1.012}
		} else {
			card.Shadow(0, 2, 10, 0, p.CardShadow)
		}
		if selected {
			border, borderW = t.Accent, 2
		}
		card.Background(bg).Border(borderW, border).
			InsetShadow(0, 1, 0, 0, p.CardInsetHi).
			Transition(theme.ColorEase).AnimatePose(pose, ui.Snappy)
	}

	if selected && a.Gallery.Drag != nil && a.Gallery.Drag.Transferring {
		card.Opacity(0.42)
	}

	card.Children(func() {
		// Photo thumbnail frame
		item, ready := a.Thumbnails.Lookup(photo.ID)
		thumbBox := ui.Box(c).FillWidth().Grow(1).MinHeight(0).Center().Clip().Radius(thumbRadius)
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
				img := ui.Image(c, item.Bitmap).Fill().Fit(fit)
				switch *fadeState {
				case 1:
					*fadeState = 2
					img.AnimatePose(ui.Pose{Scale: 0.97, Fade: 0.65}, ui.Smooth)
					c.Invalidate()
				case 2:
					img.AnimatePose(ui.Pose{}, ui.Smooth)
				}
			} else if ready {
				ui.Column(c).Center().Gap(5).Children(func() {
					icons.Logo(c, 24)
					if photo.AssetID != "" {
						ui.Button(c, "重试缩略图").FontSize(11).OnClick(func() { a.Thumbnails.Retry(photo.ID) })
					} else {
						ui.Text(c, "无可用预览").FontSize(11.5).TextColor(t.TextMuted)
					}
				})
			} else {
				icons.LoadingLogo(c, 26, "")
			}
			if photo.IsVideo() {
				ui.Row(c).Absolute().Right(5).Bottom(5).Gap(4).AlignItems(ui.Center).
					Padding(3, 5).Radius(5).Background(ui.RGBA(0, 0, 0, 0.72)).PassThrough().Children(func() {
					ui.Icon(c, icons.Play).FontSize(10).TextColor(ui.Hex("#FFFFFF"))
					ui.Text(c, format.Duration(photo.Duration)).FontSize(10).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
			}
		})

		if square {
			return
		}
		fontSize, gap, badgePadding := float32(10.5), float32(6), float32(5)
		if shortMetadata {
			fontSize, gap, badgePadding = 9.5, 4, 3
			if len(taken) >= 16 && taken[4] == '-' && taken[7] == '-' && taken[10] == ' ' {
				taken = taken[5:]
			}
		}
		kindBg, kindFg := p.PillBg, p.PillText
		switch photo.Kind {
		case "RAW":
			kindBg, kindFg = p.RawBg, p.RawText
		case "JPEG":
			kindBg, kindFg = p.JpegBg, p.JpegText
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(gap).
			Padding(state.GalleryMetadataVerticalPadding, metadataSidePadding).Children(func() {
			ui.Text(c, taken).Grow(1).MinWidth(0).SingleLine().FontSize(fontSize).TextColor(t.TextMuted)
			if size != "" {
				ui.Text(c, size).Shrink(0).SingleLine().FontSize(fontSize).TextColor(t.TextMuted)
			}
			if photo.Kind != "" {
				ui.Box(c).Padding(1, badgePadding).Radius(4).Background(kindBg).Shrink(0).Children(func() {
					ui.Text(c, photo.Kind).FontSize(9.5).Bold().TextColor(kindFg).SingleLine()
				})
			}
		})
	})
}

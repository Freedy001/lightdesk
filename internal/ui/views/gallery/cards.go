package gallery

import (
	"fmt"
	"path/filepath"
	"slices"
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
	item, ok := a.GalleryItemAt(pos)
	if !ok {
		return
	}
	i := item.PhotoIdx
	photo := a.Photos[i]
	burst := item.Burst
	isMultiBurst := burst != nil && len(burst.PhotoIndices) > 1
	isCollapsedBurst := isMultiBurst && item.Collapsed
	pickedInBurst := 0
	if isMultiBurst {
		pickedInBurst = a.GroupPickedCount(burst)
	}
	selected := a.IsSelected(i) || (isCollapsedBurst && pickedInBurst > 0)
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

	if isCollapsedBurst && !square {
		// Subtle stacked paper tabs behind collapsed burst cards.
		ui.Box(c.Key("stack-back-2-"+burst.ID)).Absolute().
			Left(bounds.X+14).Top(bounds.Y-6).Size(max(12, bounds.W-28), 8).
			Radius(6).Background(p.SurfaceMuted).Border(1, p.CardBorder).Opacity(0.75).PassThrough()
		ui.Box(c.Key("stack-back-1-"+burst.ID)).Absolute().
			Left(bounds.X+7).Top(bounds.Y-3).Size(max(12, bounds.W-14), 8).
			Radius(8).Background(p.CardHoverBg).Border(1, p.CardBorder).Opacity(0.92).PassThrough()
	}

	card := ui.Column(c.Key(photo.ID)).Absolute().Left(bounds.X).Top(bounds.Y).
		Size(bounds.W, bounds.H).Clip().
		Cursor(ui.CursorPointer).
		Role(ui.RoleListItem).Label(photo.Name).PositionInSet(pos+1, a.GalleryItemCount()).
		AccessSelected(selected).
		OnClick(func() { a.SelectPhoto(pos, 0) })
	if square || shortMetadata {
		var info []string
		for _, field := range []string{taken, size, photo.Kind} {
			if field != "" {
				info = append(info, field)
			}
		}
		if isCollapsedBurst {
			info = append(info, fmt.Sprintf("%d 张连拍", len(burst.PhotoIndices)))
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
		if isMultiBurst {
			if m.Item("进入连拍对比选片").Chosen() {
				a.OpenBurstReview(burst.ID, -1)
			}
			expandLabel := "展开此连拍组"
			if !item.Collapsed {
				expandLabel = "收起此连拍组"
			}
			if m.Item(expandLabel).Chosen() {
				a.ToggleExpandBurstGroup(burst.ID)
			}
			if m.Item("仅选中本组推荐帧").Chosen() {
				a.PickBurstRecommendedOnly(burst.ID)
			}
			m.Separator()
		}
		openLabel := "预览照片"
		if photo.IsVideo() {
			openLabel = "播放视频"
		}
		if m.Item(openLabel).Chosen() {
			a.Preview.Dir = 0
			filteredPos := slices.Index(a.Filtered, i)
			if filteredPos < 0 {
				filteredPos = pos
			}
			a.OpenPreview(i, filteredPos)
		}
		if !photo.IsVideo() && a.SourceCaps().SupportsSimilarSearch {
			if m.Item("查找相似图片").Chosen() {
				a.FindSimilarPhotos(photo)
			}
		}
		m.Separator()
		if m.Item(copyLabel).Shortcut(ui.Cmd, ui.KeyC).Disabled(n == 0 || photo.AssetID != "" && (a.Task != "" || a.Picking)).Chosen() {
			a.CopySelectionToClipboard(c)
		}
		if photo.AssetID == "" {
			pasteLabel := "粘贴"
			if folder := a.ActiveFolder(); folder != "" {
				pasteLabel = "粘贴到 " + filepath.Base(folder)
			}
			if m.Item(pasteLabel).Shortcut(ui.Cmd, ui.KeyV).Disabled(!a.CanImportToFolder()).Chosen() {
				a.PasteFromClipboard(c)
			}
		}
		copyDisabled := n == 0 || !a.CanQueueCopy()
		if m.Item("复制到目标文件夹…").Disabled(copyDisabled).Chosen() {
			a.CopySelected(false)
		}
		if m.Item("复制到目标文件夹（按拍摄日期建子文件夹）…").Disabled(copyDisabled).Chosen() {
			a.CopySelected(true)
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
			if syncLabel, transferring, showSync := a.PhotoSyncBadge(photo); showSync {
				badgeBg := ui.RGBA(18, 18, 22, 0.76)
				badgeBdr := ui.RGBA(255, 255, 255, 0.18)
				badgeFg := ui.Hex("#F4F4F5")
				badgeIcon := icons.Cloud
				if transferring {
					badgeBg = ui.RGBA(18, 30, 48, 0.86)
					badgeBdr = p.Cobalt.Alpha(0.50)
					badgeFg = ui.Hex("#93C5FD")
					if syncLabel == "下载中" {
						badgeIcon = icons.CloudDown
					} else {
						badgeIcon = icons.CloudUp
					}
				}
				ui.Row(c).Absolute().Left(6).Top(6).Gap(3.5).AlignItems(ui.Center).
					Padding(2, 6).Radius(999).PassThrough().
					Background(badgeBg).Border(1, badgeBdr).Children(func() {
					ui.Icon(c, badgeIcon).FontSize(10).TextColor(badgeFg)
					ui.Text(c, syncLabel).FontSize(9.5).FontWeight(600).TextColor(badgeFg).SingleLine()
				})
			}
			if isCollapsedBurst {
				badgeBg := ui.RGBA(18, 18, 22, 0.76)
				badgeLabel := fmt.Sprintf("%d 张", len(burst.PhotoIndices))
				if pickedInBurst > 0 {
					badgeBg = p.Cobalt.Alpha(0.92)
					badgeLabel = fmt.Sprintf("✓ %d/%d", pickedInBurst, len(burst.PhotoIndices))
				}
				badge := ui.ButtonBase(c.Key("burst-badge-"+burst.ID)).Absolute().Right(6).Top(6).
					Padding(2.5, 7).Radius(999).AlignItems(ui.Center).Gap(4).
					Cursor(ui.CursorPointer).Background(badgeBg).
					Border(1, ui.RGBA(255, 255, 255, 0.24)).
					Label("展开连拍组").Tooltip("点击展开连拍组，双击卡片进入对比选片").
					OnClick(func() { a.ToggleExpandBurstGroup(burst.ID) })
				badge.Children(func() {
					if pickedInBurst == 0 {
						ui.Icon(c, icons.BurstOn).FontSize(11).TextColor(ui.Hex("#FFFFFF"))
					}
					ui.Text(c, badgeLabel).FontSize(10.5).FontWeight(650).TextColor(ui.Hex("#FFFFFF")).SingleLine().
						ContentTransition(ui.ContentTransition{Numeric: true})
				})
			} else if isMultiBurst {
				ui.Box(c).Absolute().Right(6).Top(6).Padding(2, 6).Radius(999).PassThrough().
					Background(ui.RGBA(18, 18, 22, 0.68)).Border(1, ui.RGBA(255, 255, 255, 0.18)).Children(func() {
					ui.Text(c, "连拍").FontSize(9.5).FontWeight(600).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
			}
			if isMultiBurst && a.Cull.Config.AutoRecommend && burst.RecommendedID == photo.ID {
				ui.Box(c).Absolute().Left(6).Bottom(6).Padding(2, 6).Radius(6).PassThrough().
					Background(ui.RGBA(18, 18, 22, 0.76)).Border(1, p.Amber.Alpha(0.45)).Children(func() {
					ui.Text(c, "★ 推荐").FontSize(9.5).FontWeight(600).TextColor(ui.Hex("#FFE3A8")).SingleLine()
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

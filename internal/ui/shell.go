package ui

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
	"lightdesk/internal/ui/views/gallery"
	"lightdesk/internal/ui/views/preview"
	"lightdesk/internal/ui/views/results"
	"lightdesk/internal/ui/views/sidebar"
	"lightdesk/internal/ui/views/statusbar"
	"lightdesk/internal/ui/views/toolbar"
)

// rootView binds the top-level application layout shell to app state.
func rootView(a *state.Browser) func(*ui.Context) {
	return func(c *ui.Context) {
		if a.Gallery.Drag == nil && len(a.ScanWaiting) > 0 {
			photos := a.ScanWaiting
			a.ScanWaiting = nil
			a.AppendScanPhotos(photos)
		}
		a.FlushSearchResults()
		t, p := theme.Apply(c, a.Theme)
		vibrant := c.Vibrancy()
		if vibrant {
			c.Root().Background(ui.Transparent)
		} else {
			c.Root().Background(p.Canvas)
		}

		ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
			sidebar.View(a, c, t, p, vibrant)
			ui.Box(c).Width(1).FillHeight().Background(p.SidebarBorder).Children(func() {
				ui.Box(c).FillWidth().Height(state.TopBarHeight).DragWindow()
			})
			mainStage(a, c, t, p)
		})

		if !a.Preview.Open && !a.NewFolderOpen && !a.Search.DetailsOpen && !a.Sync.ConflictDialogOpen {
			c.OnWindowShortcut(ui.Cmd, ui.KeyF, func() { a.Search.Field.SelectAll(c) })
		}
		if !a.Preview.Open && !a.NewFolderOpen && !a.Search.DetailsOpen && !a.Sync.ConflictDialogOpen && !c.FocusTakesText() {
			for _, mods := range []ui.Modifiers{ui.Super, ui.Ctrl} {
				c.OnWindowShortcut(mods, ui.KeyA, a.SelectAll)
				c.OnWindowShortcut(mods, ui.KeyC, func() { a.CopySelectionToClipboard(c) })
				c.OnWindowShortcut(mods, ui.KeyR, a.RefreshCurrentSource)
				if !a.SystemPhotos.Active {
					c.OnWindowShortcut(mods, ui.KeyV, func() { a.PasteFromClipboard(c) })
					c.OnWindowShortcut(mods, ui.KeyZ, func() {
						if a.CanUndo() {
							a.Undo()
						} else {
							a.UndoBurstAutoPick()
						}
					})
				}
				c.OnWindowShortcut(mods|ui.Shift, ui.KeyD, func() { a.ToggleTheme(p.Dark) })
			}
			if !a.SystemPhotos.Active {
				c.OnWindowShortcut(ui.Super, ui.KeyBackspace, a.DeleteSelected)
				c.OnWindowShortcut(0, ui.KeyDelete, a.DeleteSelected)
			}
			c.OnWindowShortcut(0, ui.KeySpace, a.OpenSelection)
			c.OnWindowShortcut(0, ui.KeyEscape, func() {
				if a.Search.IndexPopoverOpen {
					a.Search.IndexPopoverOpen = false
					return
				}
				if a.Search.SimilarPhoto != nil {
					a.ClearSimilarSearch()
					return
				}
				a.ClearSelection()
			})
		}
		if d := a.Gallery.Drag; d != nil && d.Transferring {
			dragTransferBadge(a, c, t, p, d)
		}
		preview.Dialog(a, c, t, p)
		results.NewFolderDialog(a, c, t, p)
		results.SearchDialog(a, c, t, p)
		results.SyncConflictDialog(a, c, t, p)
	}
}

func dragTransferBadge(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, d *state.Marquee) {
	n := len(a.Selected)
	if n == 0 {
		return
	}
	const gatherDuration = 240 * time.Millisecond
	progress := float32(1)
	if !d.GatherAt.IsZero() {
		elapsed := c.Now().Sub(d.GatherAt)
		if elapsed < gatherDuration {
			progress = max(float32(0), float32(elapsed)/float32(gatherDuration))
			c.After(16 * time.Millisecond)
		}
	}
	inv := 1 - progress
	ease := 1 - inv*inv*inv

	overSidebar := d.WinPointer.X < state.SidebarWidth+8
	stackScale := float32(1.0)
	anchorX, anchorY := d.WinPointer.X, d.WinPointer.Y
	if overSidebar {
		stackScale = 0.72
		anchorX += 28
		anchorY += 22
	}
	const maxCardSide float32 = 112
	var topW, topH float32 = 92 * stackScale, 74 * stackScale
	for idx, card := range d.Stack {
		bmp := a.Thumbnails.Bitmap(card.PhotoID)
		cw, ch := float32(92), float32(74)
		if bmp != nil {
			if bw, bh := bmp.Size(); bw > 0 && bh > 0 {
				if bw >= bh {
					cw = maxCardSide
					ch = max(44, maxCardSide*float32(bh)/float32(bw))
				} else {
					ch = maxCardSide
					cw = max(44, maxCardSide*float32(bw)/float32(bh))
				}
			}
		}
		cw *= stackScale
		ch *= stackScale
		if idx == len(d.Stack)-1 {
			topW, topH = cw, ch
		}
		dx := card.FromDX*(1-ease) + card.FanDX*stackScale*ease
		dy := card.FromDY*(1-ease) + card.FanDY*stackScale*ease
		angle := card.FanAngle * ease
		scale := 1.0 + 0.12*(1-ease)

		box := ui.Box(c.Key(card.PhotoID)).Absolute().
			Left(anchorX+dx-cw/2).
			Top(anchorY+dy-ch/2).
			Size(cw, ch).Radius(6).Clip().PassThrough().
			Background(p.PhotoBg).
			Border(1, ui.RGBA(255, 255, 255, 0.45)).
			Shadow(0, 10, 26, 0, ui.RGBA(0, 0, 0, 0.36)).
			Opacity(card.Alpha).
			Transform(ui.Scaling(scale, scale).Then(ui.Rotation(angle)))
		box.Children(func() {
			if bmp != nil {
				ui.Image(c, bmp).Fill().Fit(ui.Contain)
			} else {
				ui.Box(c).Fill().Center().Background(p.ShimmerBase).Children(func() {
					icons.Logo(c, 26)
				})
			}
		})
	}

	copyMode := d.Mods&ui.Alt != 0
	if n > 1 || copyMode {
		badgeBg := ui.Hex("#FF3B30")
		badgeText := fmt.Sprint(n)
		if copyMode {
			badgeBg = ui.Hex("#34C759")
			badgeText = fmt.Sprintf("+%d", n)
		}
		ui.Box(c).Absolute().
			Left(anchorX-topW/2-11).
			Top(anchorY-topH/2-11).
			MinWidth(24).Padding(2.5, 7).Radius(999).Center().PassThrough().
			Background(badgeBg).
			Border(1.5, ui.RGBA(255, 255, 255, 0.90)).
			Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.34)).
			Opacity(ease).Children(func() {
			ui.Text(c, badgeText).FontSize(11.5).Bold().TextColor(ui.Hex("#FFFFFF")).SingleLine()
		})
	}

	if a.Folders != nil && a.Folders.DropTarget != "" {
		action := "移动到 "
		tint := p.GlassAccent
		ic := icons.Folder
		if copyMode {
			action = "复制到 "
			tint = t.Success.Alpha(0.84)
			ic = icons.Copy
		}
		label := action + filepath.Base(a.Folders.DropTarget)
		w, h := c.Size()
		px := max(float32(12), min(w-180, anchorX-60))
		py := max(float32(12), min(h-44, anchorY+topH/2+10))
		ui.Row(c).Absolute().Left(px).Top(py).Padding(6, 12).Radius(999).Gap(6).
			AlignItems(ui.Center).PassThrough().
			Material(glass.Glass{Tint: tint}).
			Shadow(0, 8, 22, 0, p.PreviewShadow).Children(func() {
			ui.Icon(c, ic).FontSize(12.5).TextColor(p.GlassText)
			ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.GlassText).SingleLine()
		})
	}
}

func mainStage(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	topInset := a.GalleryTopInset()
	stage := ui.Box(c).Grow(1).MinWidth(0).FillHeight().Background(p.Canvas).Clip()
	if dropped := stage.DroppedFiles(); len(dropped) > 0 && !a.Search.DetailsOpen && !a.Sync.ConflictDialogOpen && !a.SystemPhotos.Active {
		a.ImportFilesToActiveFolder(dropped)
	}
	dragOver := stage.FileDragOver() && !a.Search.DetailsOpen && !a.Sync.ConflictDialogOpen && !a.SystemPhotos.Active
	stage.Children(func() {
		// Layer 1: Full-bleed gallery or empty state (scrolls right under the Liquid Glass bar)
		if a.GalleryCount() > 0 {
			gallery.View(a, c, t, p, topInset)
		} else {
			a.SuspendSystemThumbnails()
			gallery.Empty(a, c, t, p, topInset)
		}

		// Layer 2: Soft scroll edge fade under floating top command bar
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(topInset - 4).PassThrough().
			Material(glass.ScrollEdge{Hard: true, Background: p.ScrollEdgeBg})

		// Layer 3: Unified single-row floating Liquid Glass command bar
		toolbar.View(a, c, t, p)

		// Layer 4: Bottom-right content-hugging Liquid Glass loupe pill
		statusbar.View(a, c, t, p)

		// Layer 5: External file drag-and-drop feedback overlay
		if dragOver {
			dropOverlay(a, c, t, p, topInset)
		}
	})
}

func dropOverlay(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette, topInset float32) {
	canImport := a.CanImportToFolder()
	borderCol := t.TextMuted.Alpha(0.45)
	tint := p.GlassTint
	title := "当前页面不支持拖入照片"
	sub := "请先切换到左侧「文件夹」并选择一个目标文件夹"
	icon := icons.Alert
	iconCol := t.Warning
	if canImport {
		borderCol = t.Accent
		tint = p.GlassTint
		title = "松开以导入到「" + filepath.Base(a.ActiveFolder()) + "」"
		sub = "支持 JPEG、PNG、GIF、WebP、BMP、TIFF、HEIC、ARW 和 DNG"
		icon = icons.Folder
		iconCol = t.Accent
	}
	ui.Box(c).Absolute().Top(topInset).Left(18).Right(18).Bottom(state.GalleryBottomInset+4).
		Radius(20).Center().PassThrough().
		Background(p.Canvas.Alpha(0.76)).
		Border(2, borderCol).
		Children(func() {
			ui.Column(c).Padding(22, 28).Radius(20).Center().Gap(8).
				Material(glass.Glass{Tint: tint}).
				Border(1, p.CardHoverBdr).
				Shadow(0, 12, 36, 0, p.CardShadow).Children(func() {
				ui.Icon(c, icon).FontSize(26).TextColor(iconCol)
				ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(t.Text).SingleLine()
				ui.Text(c, sub).FontSize(12).TextColor(t.TextMuted).SingleLine()
			})
		})
}

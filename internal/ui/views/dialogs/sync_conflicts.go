package dialogs

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

// SyncConflictDialog renders the standalone glass modal dialog for resolving two-sided Google Drive
// sync conflicts. It is opened exclusively from the bottom-left activity popover and kept completely
// separate from the Settings dialog.
func SyncConflictDialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	sy := &a.Sync
	st := components.NewSheetStyle(t, p)

	winW, winH := c.Size()
	dlgW := float32(736)
	if winW > 0 && winW-48 < dlgW {
		dlgW = max(500, winW-48)
	}
	bodyH := float32(436)
	if winH > 0 {
		bodyH = max(240, min(468, winH-168))
	}

	const gutter = float32(14)
	components.GlassDialogPadded(c, &sy.ConflictDialogOpen, dlgW, 20, 24-gutter, 18, 24, "同步冲突", p, a.DismissSyncConflictDialog, func() {
		scrollState := ui.Local(c.Root(), "conflict-dlg-scroll", func() ui.ScrollState { return ui.ScrollState{} })
		conflicts := sy.Snapshot.Conflicts
		busy := sy.ResolvingConflictID != ""

		ui.Column(c.Key("conflict-sheet")).FillWidth().Gap(14).Children(func() {
			// Header
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Padding(0, gutter, 2, 0).Children(func() {
				ui.Box(c).Size(34, 34).Radius(10).Center().Shrink(0).
					Background(st.Amber.Alpha(0.16)).Border(1, st.Amber.Alpha(0.35)).Children(func() {
					ui.Icon(c, icons.Alert).FontSize(16).TextColor(st.Amber)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "同步冲突").FontSize(16.5).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
						if len(conflicts) > 0 {
							ui.Box(c).Padding(1.5, 8).Radius(999).Background(st.Amber.Alpha(0.18)).Children(func() {
								ui.Text(c, fmt.Sprintf("%d 项待处理", len(conflicts))).FontSize(11).FontWeight(650).TextColor(st.Amber).SingleLine()
							})
						}
					})
					ui.Text(c, "双端均有修改的文件已安全保护，请逐项或批量决定保留版本").
						FontSize(12).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
				})

				closeBtn := ui.ButtonBase(c).Size(28, 28).Radius(999).Center().Shrink(0).
					Cursor(ui.CursorPointer).Label("关闭同步冲突弹窗").OnClick(a.DismissSyncConflictDialog)
				if closeBtn.Hovered() {
					closeBtn.Background(st.HoverBg)
				}
				closeBtn.Children(func() {
					ui.Icon(c, icons.Close).FontSize(13).TextColor(st.TextMuted)
				})
			})

			ui.Box(c).FillWidth().Height(1).Margin(0, gutter, 0, 0).Background(st.Divider)

			// Batch actions strip when multiple conflicts exist
			if len(conflicts) > 1 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, gutter, 0, 0).Children(func() {
					ui.Text(c, "批量处理全部冲突：").FontSize(11.5).TextColor(st.TextMuted).Grow(1).SingleLine()
					components.SubtleButton(c, st, "全部保留双方", busy, func() {
						a.ResolveAllSyncConflicts(ldsync.ResolveKeepBoth)
					})
					components.SubtleButton(c, st, "全部使用本机", busy, func() {
						a.ResolveAllSyncConflicts(ldsync.ResolveUseLocal)
					})
					components.SubtleButton(c, st, "全部使用云端", busy, func() {
						a.ResolveAllSyncConflicts(ldsync.ResolveUseRemote)
					})
				})
			}

			// Scrollable conflict cards
			ui.Scroll(c.Key("conflict-scroll")).FillWidth().Height(bodyH).Shrink(1).
				TrackScroll(scrollState).
				ScrollbarInsets(2, 0, 2, 0).
				ScrollbarStyle(ui.ScrollbarStyle{
					TrackWidth: 10,
					ThumbWidth: 5,
					MinLength:  28,
					Thumb:      st.ScrollThumb,
					Hover:      st.ScrollThumbHover,
					Active:     st.ScrollThumbActive,
				}).Children(func() {
				ui.Column(c).FillWidth().Gap(12).Padding(2, gutter, 4, 0).Children(func() {
					if len(conflicts) == 0 {
						ui.Column(c).FillWidth().Padding(40, 20).Radius(12).Center().Gap(8).
							Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
							ui.Box(c).Size(36, 36).Radius(999).Center().Background(st.Emerald.Alpha(0.14)).Children(func() {
								ui.Icon(c, icons.Check).FontSize(17).TextColor(st.Emerald)
							})
							ui.Text(c, "所有同步冲突均已解决").FontSize(14).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
							ui.Text(c, "各设备照片目录已恢复一致").FontSize(12).TextColor(st.TextMuted).SingleLine()
						})
						return
					}
					for _, item := range conflicts {
						conflictCard(a, c, st, p, item, busy)
					}
				})
			})

			if sy.ConflictErr != "" {
				ui.Row(c.Key("conflict-err")).FillWidth().Margin(0, gutter, 0, 0).Padding(8, 12).Radius(9).
					Background(st.DangerSoft).Gap(6).AlignItems(ui.Center).Transition(theme.PillMotion).Children(func() {
					ui.Icon(c, icons.Alert).FontSize(12).TextColor(st.Danger).Shrink(0)
					ui.Text(c, sy.ConflictErr).FontSize(11.5).FontWeight(550).TextColor(st.Danger).Grow(1).MinWidth(0)
				})
			}
		})
	})
}

func conflictCard(a *state.Browser, c *ui.Context, st components.SheetStyle, p theme.Palette, item ldsync.ConflictItem, busy bool) {
	localName := filepath.Base(item.LocalRoot)
	localTime := formatUnixNano(item.LocalMtime)
	remoteTime := formatUnixNano(item.RemoteMtime)
	remoteOrigin := item.RemoteDevice
	if remoteOrigin == "" {
		remoteOrigin = "Google Drive 云端"
	}

	// Look up thumbnail bitmap from current library if the conflicted photo is loaded.
	var localBmp *ui.Bitmap
	targetAbs := filepath.Clean(item.LocalPath())
	for _, photo := range a.Photos {
		if photo.Path != "" && filepath.Clean(photo.Path) == targetAbs {
			localBmp = a.Thumbnails.Bitmap(photo.ID)
			break
		}
	}

	ui.Column(c.Key("cf-"+item.ID)).FillWidth().Padding(13, 15).Radius(12).Gap(11).
		Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
		// Card Header: Pair badge + relPath
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Box(c).Padding(2, 7).Radius(6).Background(st.Surface).Border(1, st.Divider).Shrink(0).Children(func() {
				ui.Text(c, localName).FontSize(11).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
			})
			ui.Text(c, item.RelPath).FontSize(12.5).FontWeight(600).TextColor(st.TextPrimary).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().Tooltip(item.RelPath)
		})

		// Side-by-side comparison: Local vs Remote
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Stretch).Children(func() {
			// Local side
			ui.Row(c).Grow(1).MinWidth(0).Padding(10).Radius(9).Gap(10).AlignItems(ui.Center).
				Background(st.Surface).Border(1, st.Divider).Children(func() {
				ui.Box(c).Size(54, 42).Radius(6).Clip().Center().Shrink(0).Background(p.PhotoBg).Children(func() {
					if localBmp != nil {
						ui.Image(c, localBmp).Fill().Fit(ui.Cover)
					} else {
						ui.Icon(c, icons.Folder).FontSize(16).TextColor(st.TextMuted)
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "本机版本").FontSize(12).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
					ui.Text(c, fmt.Sprintf("%s · %s", format.Bytes(item.LocalSize), localTime)).
						FontSize(11).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
					if item.LocalMD5 != "" {
						ui.Text(c, "MD5 "+shortHash(item.LocalMD5)).FontSize(10).TextColor(st.TextFaint).SingleLine()
					}
				})
			})

			// Remote side
			ui.Row(c).Grow(1).MinWidth(0).Padding(10).Radius(9).Gap(10).AlignItems(ui.Center).
				Background(st.Surface).Border(1, st.Divider).Children(func() {
				ui.Box(c).Size(54, 42).Radius(6).Center().Shrink(0).Background(st.Cobalt.Alpha(0.12)).Children(func() {
					ui.Icon(c, icons.Cloud).FontSize(17).TextColor(st.Cobalt)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "云端版本（"+remoteOrigin+"）").FontSize(12).FontWeight(650).TextColor(st.TextPrimary).SingleLine().TruncateMiddle()
					ui.Text(c, fmt.Sprintf("%s · %s", format.Bytes(item.RemoteSize), remoteTime)).
						FontSize(11).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
					if item.RemoteMD5 != "" {
						ui.Text(c, "MD5 "+shortHash(item.RemoteMD5)).FontSize(10).TextColor(st.TextFaint).SingleLine()
					}
				})
			})
		})

		// Action buttons
		cid := item.ID
		ui.Row(c).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(8).Children(func() {
			components.SubtleButton(c, st, "使用云端覆盖本机", busy, func() {
				a.ResolveSyncConflict(cid, ldsync.ResolveUseRemote)
			})
			components.SubtleButton(c, st, "使用本机覆盖云端", busy, func() {
				a.ResolveSyncConflict(cid, ldsync.ResolveUseLocal)
			})
			components.PrimarySquareButton(c, st, "保留双方", busy, func() {
				a.ResolveSyncConflict(cid, ldsync.ResolveKeepBoth)
			})
		})
	})
}

func formatUnixNano(ns int64) string {
	if ns <= 0 {
		return "未知时间"
	}
	return time.Unix(0, ns).Format("01-02 15:04")
}

func shortHash(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

package settings

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

var syncModeLabels = []string{"双向同步", "仅上传备份", "仅从云端拉取"}

func syncModeFromLabel(label string) ldsync.SyncMode {
	switch label {
	case "仅上传备份":
		return ldsync.ModeUploadOnly
	case "仅从云端拉取":
		return ldsync.ModePullOnly
	default:
		return ldsync.ModeMirror
	}
}

func syncPairsCard(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	sy := &a.Sync
	currentRoot := ""
	if a.SourceCaps().SupportsSyncBinding && a.Root != "" {
		currentRoot = filepath.Clean(a.Root)
	}

	ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
		Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
		// Card Header
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "本机与云端目录映射").FontSize(13.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
				ui.Text(c, "支持同时绑定多对目录，可选当前已打开或历史相册目录与 Google Drive 目录建立同步").
					FontSize(11.5).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
			})
			if sy.AddPairOpen {
				components.SubtleButton(c, st, "取消添加", false, a.CancelAddSyncPair)
			} else {
				components.SubtleButton(c, st, "+ 添加目录映射", false, a.BeginAddSyncPair)
			}
		})

		ui.Text(c, "照片、RAW 和视频等原文件会保留目录结构，存放在 Google Drive 的「"+a.SyncRootFolderName()+"」下。").
			FillWidth().FontSize(11.5).TextColor(st.TextMuted)

		// Inline Add Pair Drawer
		if sy.AddPairOpen {
			syncAddPairDrawer(a, c, st)
		}

		// Configured Pairs List
		if len(sy.Config.Pairs) == 0 {
			ui.Column(c).FillWidth().Padding(16, 12).Radius(10).Center().Gap(6).
				Background(st.Surface).Border(1, st.Divider).Children(func() {
				ui.Text(c, "尚未绑定同步目录").FontSize(12.5).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
				ui.Text(c, "点击上方「+ 添加目录映射」，将已打开的本地相册目录绑定到 Google Drive。").
					FontSize(11.5).TextColor(st.TextMuted)
			})
		} else {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				for _, pair := range sy.Config.Pairs {
					syncPairRow(a, c, st, pair, currentRoot)
				}
			})
		}
	})
}

func syncAddPairDrawer(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	sy := &a.Sync
	localDirs := a.AvailableSyncLocalDirs()
	if sy.AddPairLocal != "" && !containsString(localDirs, sy.AddPairLocal) {
		localDirs = append([]string{sy.AddPairLocal}, localDirs...)
	}

	ui.Column(c.Key("add-pair-drawer")).FillWidth().Padding(12).Radius(10).Gap(10).
		Background(st.Surface).Border(1, st.Cobalt.Alpha(0.45)).Transition(theme.CollapseMotion).Children(func() {
		// Row 1: Local album directory selector + Browse custom button
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Text(c, "本机相册目录（来自已打开的相册目录）").FontSize(11.5).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				if len(localDirs) > 0 {
					selectedLocal := sy.AddPairLocal
					if selectedLocal == "" {
						selectedLocal = localDirs[0]
					}
					ui.Select(c.Key("add-pair-local-select"), &selectedLocal, localDirs).Grow(1).MinWidth(0).
						Border(1, st.BorderStrong).Label("选择本机相册目录").
						OnChange(func() { a.SelectAddPairLocal(selectedLocal) })
				} else {
					ui.TextInput(c.Key("add-pair-local-input"), &sy.AddPairLocal).Grow(1).MinWidth(0).Height(32).Padding(0, 9).Radius(7).
						Background(st.SurfaceMuted).Border(1, st.BorderStrong).
						Placeholder("点击右侧选择本地文件夹…").Label("本机相册目录")
				}
				components.SubtleButton(c, st, "浏览其他…", a.Picking, a.PickCustomSyncLocalDir)
			})
		})

		// Row 2: Remote Drive folder name + Sync mode
		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "Google Drive 远程目录（位于 "+a.SyncRootFolderName()+" 下）").
					FontSize(11.5).FontWeight(550).TextColor(st.TextSecondary).SingleLine().TruncateMiddle()
				ui.TextInput(c.Key("add-pair-remote-input"), &sy.AddPairRemote).FillWidth().Height(32).Padding(0, 9).Radius(7).
					Background(st.SurfaceMuted).Border(1, st.BorderStrong).
					Placeholder("例如 A7C-Archive").Label("Google Drive 远程目录名").
					OnChange(func() { sy.AddPairErr = "" })
			})
			ui.Column(c).Width(148).Shrink(0).Gap(5).Children(func() {
				ui.Text(c, "同步模式").FontSize(11.5).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
				modeLbl := sy.AddPairMode.Label()
				ui.Select(c.Key("add-pair-mode-select"), &modeLbl, syncModeLabels).FillWidth().
					Border(1, st.BorderStrong).Label("同步模式").
					OnChange(func() { sy.AddPairMode = syncModeFromLabel(modeLbl) })
			})
		})

		// Quick-pick existing remote folders discovered on Google Drive (great for secondary devices!)
		if len(sy.RemoteFolders) > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "云端已有目录：").FontSize(11).TextColor(st.TextMuted).Shrink(0).SingleLine()
				for _, rf := range sy.RemoteFolders {
					folderName := rf.Name
					active := sy.AddPairRemote == folderName
					chip := ui.ButtonBase(c.Key("rf-"+rf.ID)).Padding(2.5, 8).Radius(999).Cursor(ui.CursorPointer).
						Label(folderName).OnClick(func() { sy.AddPairRemote = folderName })
					bg := st.SurfaceMuted
					fg := st.TextSecondary
					bdr := st.Divider
					if active {
						bg = st.Cobalt.Alpha(0.14)
						fg = st.Cobalt
						bdr = st.Cobalt.Alpha(0.45)
					} else if chip.Hovered() {
						bg = st.HoverBg
						fg = st.TextPrimary
					}
					chip.Background(bg).Border(1, bdr).Children(func() {
						ui.Text(c, folderName).FontSize(11).FontWeight(550).TextColor(fg).SingleLine()
					})
				}
			})
		}

		if sy.AddPairErr != "" {
			ui.Text(c, sy.AddPairErr).FontSize(11.5).TextColor(st.Danger)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			components.SubtleButton(c, st, "取消", false, a.CancelAddSyncPair)
			components.PrimarySquareButton(c, st, "确认绑定", false, a.ConfirmAddSyncPair)
		})
	})
}

func syncPairRow(a *state.Browser, c *ui.Context, st components.SheetStyle, pair ldsync.SyncPair, currentRoot string) {
	isCurrent := currentRoot != "" && filepath.Clean(pair.LocalRoot) == currentRoot
	ps, hasStatus := a.PairStatusFor(pair.ID)

	bdr := st.Divider
	if isCurrent {
		bdr = st.Cobalt.Alpha(0.42)
	}

	ui.Column(c.Key("pair-"+pair.ID)).FillWidth().Padding(10, 12).Radius(10).Gap(7).
		Background(st.Surface).Border(1, bdr).Children(func() {
		// Top Row: Local <-> Remote + Mode Select + Switch + Delete
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, filepath.Base(pair.LocalRoot)).FontSize(12.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
					if isCurrent {
						ui.Box(c).Padding(1.5, 6).Radius(999).Background(st.Cobalt.Alpha(0.14)).Shrink(0).Children(func() {
							ui.Text(c, "当前相册").FontSize(10).FontWeight(600).TextColor(st.Cobalt).SingleLine()
						})
					}
					ui.Text(c, "↔").FontSize(11.5).TextColor(st.TextFaint).SingleLine()
					remoteDisplay := a.SyncRootFolderName() + " / " + pair.RemoteRootName
					ui.Text(c, remoteDisplay).FontSize(11.5).FontWeight(550).TextColor(st.Cobalt).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
				})
				ui.Text(c, pair.LocalRoot).FontSize(10.5).TextColor(st.TextMuted).SingleLine().TruncateMiddle().Tooltip(pair.LocalRoot)
			})

			modeLbl := pair.Mode.Label()
			pairID := pair.ID
			ui.Select(c.Key("mode-"+pair.ID), &modeLbl, syncModeLabels).Width(116).Shrink(0).
				Border(1, st.BorderStrong).Label("目录同步模式").
				OnChange(func() { a.SetSyncPairMode(pairID, syncModeFromLabel(modeLbl)) })

			enabled := pair.Enabled
			ui.Switch(c.Key("en-"+pair.ID), &enabled).Label("启用此目录同步").
				OnChange(func() { a.ToggleSyncPairEnabled(pairID) })

			delBtn := ui.ButtonBase(c.Key("del-"+pair.ID)).Size(26, 26).Radius(7).Center().Shrink(0).
				Cursor(ui.CursorPointer).Label("移除此目录映射").Tooltip("移除此目录映射（不会删除本地或云端照片）").
				OnClick(func() { a.RemoveSyncPair(pairID) })
			if delBtn.Hovered() {
				delBtn.Background(st.DangerSoft)
			}
			delBtn.Children(func() {
				fg := st.TextMuted
				if delBtn.Hovered() {
					fg = st.Danger
				}
				ui.Icon(c, icons.Trash).FontSize(12.5).TextColor(fg)
			})
		})

		// Footer status line
		statusText := "等待首次同步 · 全量同步所有文件与子目录"
		statusCol := st.TextMuted
		if !pair.Enabled {
			statusText = "已暂停此目录同步"
		} else if hasStatus {
			switch {
			case ps.Syncing:
				statusText = "正在同步此目录…"
				statusCol = st.Cobalt
			case ps.LastError != "":
				statusText = "异常：" + ps.LastError
				statusCol = st.Danger
			case !ps.LastSyncAt.IsZero():
				statusText = fmt.Sprintf("上次同步 %s · 已追踪 %d 项（全部格式）", ps.LastSyncAt.Format("15:04"), ps.TotalFiles)
			}
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, statusText).FontSize(11).TextColor(statusCol).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
			if pair.Enabled && a.SyncConnected() {
				pid := pair.ID
				syncBusy := a.SyncIndicatorVisible() || a.Sync.Snapshot.Paused || ps.Syncing
				components.TextActionButton(c, "立即同步", "立即同步此目录", st.Cobalt, syncBusy, func() {
					a.TriggerPairSyncNow(pid)
				})
			}
		})
	})
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

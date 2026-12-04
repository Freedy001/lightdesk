package results

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/sync/gdrive"
	"lightdesk/internal/ui/format"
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

var proxyModeLabels = []string{"跟随系统代理", "自定义代理", "直连"}

func proxyModeLabel(m ldsync.ProxyMode) string {
	switch m.Normalize() {
	case ldsync.ProxyCustom:
		return "自定义代理"
	case ldsync.ProxyDirect:
		return "直连"
	default:
		return "跟随系统代理"
	}
}

func proxyModeFromLabel(label string) ldsync.ProxyMode {
	switch label {
	case "自定义代理":
		return ldsync.ProxyCustom
	case "直连":
		return ldsync.ProxyDirect
	default:
		return ldsync.ProxySystem
	}
}

// syncSettingsTab renders the Google Drive cloud sync configuration tab inside Lightdesk's unified Settings sheet.
// Pending conflicts are intentionally NOT shown here; they live in the standalone SyncConflictDialog.
func syncSettingsTab(a *state.Browser, c *ui.Context, st sheetStyle) {
	ui.Column(c).FillWidth().Gap(14).Children(func() {
		syncAccountCard(a, c, st)
		syncPairsCard(a, c, st)
		syncSafetyAndNetworkCard(a, c, st)
		syncDevicesCard(a, c, st)
	})
}

func syncAccountCard(a *state.Browser, c *ui.Context, st sheetStyle) {
	sy := &a.Sync
	acct := sy.Config.Account
	connected := a.SyncConnected()

	ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
		Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
		if connected {
			initial := "G"
			name := acct.DisplayName
			if name == "" {
				name = acct.Email
			}
			if runes := []rune(strings.TrimSpace(name)); len(runes) > 0 {
				initial = strings.ToUpper(string(runes[0]))
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Size(32, 32).Radius(999).Center().Shrink(0).
					Background(st.cobalt).Children(func() {
					ui.Text(c, initial).FontSize(13).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, name).FontSize(13.5).FontWeight(600).TextColor(st.textPrimary).SingleLine().TruncateMiddle()
						ui.Box(c).Padding(1.5, 7).Radius(999).Background(st.emerald.Alpha(0.14)).Shrink(0).Children(func() {
							ui.Text(c, "已连接").FontSize(10).FontWeight(600).TextColor(st.emerald).SingleLine()
						})
					})
					sub := acct.Email
					if sub == "" {
						sub = "Google Drive · drive.file 最小权限"
					} else {
						sub += " · Google Drive（drive.file）"
					}
					ui.Text(c, sub).FontSize(11.5).TextColor(st.textMuted).SingleLine().TruncateMiddle()
				})
				subtleBtn(c, st, "立即同步", sy.Snapshot.Phase == ldsync.PhaseSyncing || a.SyncEnabledPairCount() == 0, a.TriggerSyncNow)
				subtleBtn(c, st, "退出登录", sy.AuthBusy, a.SignOutGoogleDrive)
			})

			if acct.QuotaLimit > 0 {
				ratio := min(1.0, max(0.0, float64(acct.QuotaUsed)/float64(acct.QuotaLimit)))
				pct := int(ratio * 100)
				ui.Column(c).FillWidth().Gap(5).Children(func() {
					ui.Box(c).FillWidth().Height(5).Radius(999).Background(st.divider).Clip().Children(func() {
						ui.Box(c).WidthPercent(float32(ratio * 100)).FillHeight().Radius(999).Background(st.cobalt)
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("云端已用 %s / %s（%d%%）", format.Bytes(acct.QuotaUsed), format.Bytes(acct.QuotaLimit), pct)).
							FontSize(11).TextColor(st.textMuted).Grow(1).SingleLine()
						refreshLbl := "刷新云端目录"
						if sy.LoadingFolders {
							refreshLbl = "刷新中…"
						}
						textActionBtn(c, refreshLbl, "刷新云端目录", st.cobalt, sy.LoadingFolders, a.RefreshSyncAccountAndFolders)
					})
				})
			}
		} else {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Box(c).Size(34, 34).Radius(10).Center().Shrink(0).
					Background(st.cobalt.Alpha(0.14)).Children(func() {
					ui.Icon(c, icons.Cloud).FontSize(17).TextColor(st.cobalt)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "Google Drive 云盘账号").FontSize(13.5).FontWeight(600).TextColor(st.textPrimary).SingleLine()
					ui.Text(c, "使用 OAuth 2.0 PKCE 安全登录，仅访问 Lightdesk Photos 同步目录").
						FontSize(11.5).TextColor(st.textMuted).SingleLine().TruncateMiddle()
				})
				loginLbl := "登录 Google 账号"
				if sy.AuthBusy {
					loginLbl = "等待浏览器授权…"
				}
				primarySquareBtn(c, st, loginLbl, sy.AuthBusy, a.SignInGoogleDrive)
			})
		}

		// OAuth Desktop Client ID / Secret configuration
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			toggleLbl := "展开配置 OAuth 客户端凭据"
			toggleCol := st.cobalt
			if sy.OAuthConfigOpen {
				toggleLbl = "收起 OAuth 客户端凭据"
				toggleCol = st.textSecondary
			} else if sy.Config.OAuthClientID != "" {
				toggleLbl = "已使用自定义 OAuth Client ID（点击修改）"
				toggleCol = st.textMuted
			} else if gdrive.HasDefaultCredentials() {
				toggleLbl = "自定义 OAuth 客户端凭据（已内置默认，可选）"
				toggleCol = st.textMuted
			}
			toggleBtn := ui.ButtonBase(c.Key("toggle-oauth-creds")).Padding(3, 7).Radius(6).
				AlignItems(ui.Center).Gap(4).Cursor(ui.CursorPointer).
				Label("展开或收起 OAuth 凭据配置").
				OnClick(func() { sy.OAuthConfigOpen = !sy.OAuthConfigOpen })
			if toggleBtn.Hovered() {
				toggleBtn.Background(st.hoverBg)
			}
			toggleBtn.Children(func() {
				ic := icons.ChevronRight
				if sy.OAuthConfigOpen {
					ic = icons.ChevronDown
				}
				ui.Icon(c, ic).FontSize(11).TextColor(toggleCol)
				ui.Text(c, toggleLbl).FontSize(11.5).FontWeight(550).TextColor(toggleCol).SingleLine()
			})

			// Help "?" icon button to the right of the OAuth credentials toggle; hovering shows setup guide.
			helpBtn := ui.ButtonBase(c.Key("oauth-help-btn")).Size(18, 18).Radius(999).Center().Shrink(0).
				Cursor(ui.CursorPointer).Label("查看 OAuth 凭据配置说明").
				OnClick(func() { sy.OAuthConfigOpen = true })
			helpHovered := helpBtn.Hovered()
			helpBg := st.surface
			helpBdr := st.borderStrong
			helpFg := st.textMuted
			if helpHovered {
				helpBg = st.cobalt.Alpha(0.16)
				helpBdr = st.cobalt.Alpha(0.55)
				helpFg = st.cobalt
			}
			helpBtn.Background(helpBg).Border(1, helpBdr).Transition(theme.ColorEase).Children(func() {
				ui.Text(c, "?").FontSize(11).FontWeight(700).TextColor(helpFg).SingleLine()
			})
			if helpHovered {
				oauthSetupHoverCard(c, st, helpBtn)
			}

			ui.Box(c).Grow(1)
			if sy.Config.DeviceName != "" {
				ui.Text(c, "本机标识："+sy.Config.DeviceName).FontSize(11).TextColor(st.textFaint).SingleLine()
			}
		})

		if sy.OAuthConfigOpen {
			ui.Column(c.Key("oauth-creds-drawer")).FillWidth().Padding(10, 12).Radius(9).Gap(8).
				Background(st.surface).Border(1, st.divider).Transition(theme.CollapseMotion).Children(func() {
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, "OAuth Client ID（桌面应用）").FontSize(11.5).FontWeight(550).TextColor(st.textSecondary).SingleLine()
						cid := ui.TextInput(c.Key("gdrive-client-id"), &sy.Config.OAuthClientID).FillWidth().Height(32).Padding(0, 9).Radius(7).
							Background(st.surfaceMuted).Border(1, st.borderStrong).
							Placeholder("xxx.apps.googleusercontent.com").Label("OAuth Client ID").
							OnSubmit(func() { a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret) })
						if cid.FocusLeft() {
							a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret)
						}
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, "Client Secret（按需填写）").FontSize(11.5).FontWeight(550).TextColor(st.textSecondary).SingleLine()
						sec := ui.TextInput(c.Key("gdrive-client-secret"), &sy.Config.OAuthClientSecret).FillWidth().Height(32).Padding(0, 9).Radius(7).
							Background(st.surfaceMuted).Border(1, st.borderStrong).Password().
							Placeholder("GOCSPX-…").Label("OAuth Client Secret").
							OnSubmit(func() { a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret) })
						if sec.FocusLeft() {
							a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret)
						}
					})
				})
				ui.Text(c, "留空将直接使用 Lightdesk 内置的默认 Google OAuth 凭据；如需使用独立配额，可在此覆盖或通过环境变量 LIGHTDESK_GDRIVE_CLIENT_ID / LIGHTDESK_GDRIVE_CLIENT_SECRET 提供。").
					FontSize(11).TextColor(st.textMuted)
			})
		}

		if sy.AuthErr != "" {
			ui.Row(c).FillWidth().Padding(8, 10).Radius(8).Background(st.dangerSoft).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(12).TextColor(st.danger).Shrink(0)
				ui.Text(c, sy.AuthErr).FontSize(11.5).TextColor(st.danger).Grow(1).MinWidth(0)
			})
		}
	})
}

func syncPairsCard(a *state.Browser, c *ui.Context, st sheetStyle) {
	sy := &a.Sync
	currentRoot := ""
	if !a.SystemPhotos.Active && a.Root != "" {
		currentRoot = filepath.Clean(a.Root)
	}

	ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
		Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
		// Card Header
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "本机与云端目录映射").FontSize(13.5).FontWeight(600).TextColor(st.textPrimary).SingleLine()
				ui.Text(c, "支持同时绑定多对目录，可选当前已打开或历史相册目录与 Google Drive 目录建立同步").
					FontSize(11.5).TextColor(st.textMuted).SingleLine().TruncateMiddle()
			})
			if sy.AddPairOpen {
				subtleBtn(c, st, "取消添加", false, a.CancelAddSyncPair)
			} else {
				subtleBtn(c, st, "+ 添加目录映射", false, a.BeginAddSyncPair)
			}
		})

		ui.Text(c, "照片、RAW 和视频等原文件会保留目录结构，存放在 Google Drive 的「"+gdrive.DefaultRootFolderName+"」下。").
			FillWidth().FontSize(11.5).TextColor(st.textMuted)

		// Inline Add Pair Drawer
		if sy.AddPairOpen {
			syncAddPairDrawer(a, c, st)
		}

		// Configured Pairs List
		if len(sy.Config.Pairs) == 0 {
			ui.Column(c).FillWidth().Padding(16, 12).Radius(10).Center().Gap(6).
				Background(st.surface).Border(1, st.divider).Children(func() {
				ui.Text(c, "尚未绑定同步目录").FontSize(12.5).FontWeight(550).TextColor(st.textSecondary).SingleLine()
				ui.Text(c, "点击上方「+ 添加目录映射」，将已打开的本地相册目录绑定到 Google Drive。").
					FontSize(11.5).TextColor(st.textMuted)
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

func syncAddPairDrawer(a *state.Browser, c *ui.Context, st sheetStyle) {
	sy := &a.Sync
	localDirs := a.AvailableSyncLocalDirs()
	if sy.AddPairLocal != "" && !containsString(localDirs, sy.AddPairLocal) {
		localDirs = append([]string{sy.AddPairLocal}, localDirs...)
	}

	ui.Column(c.Key("add-pair-drawer")).FillWidth().Padding(12).Radius(10).Gap(10).
		Background(st.surface).Border(1, st.cobalt.Alpha(0.45)).Transition(theme.CollapseMotion).Children(func() {
		// Row 1: Local album directory selector + Browse custom button
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Text(c, "本机相册目录（来自已打开的相册目录）").FontSize(11.5).FontWeight(550).TextColor(st.textSecondary).SingleLine()
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				if len(localDirs) > 0 {
					selectedLocal := sy.AddPairLocal
					if selectedLocal == "" {
						selectedLocal = localDirs[0]
					}
					ui.Select(c.Key("add-pair-local-select"), &selectedLocal, localDirs).Grow(1).MinWidth(0).
						Border(1, st.borderStrong).Label("选择本机相册目录").
						OnChange(func() { a.SelectAddPairLocal(selectedLocal) })
				} else {
					ui.TextInput(c.Key("add-pair-local-input"), &sy.AddPairLocal).Grow(1).MinWidth(0).Height(32).Padding(0, 9).Radius(7).
						Background(st.surfaceMuted).Border(1, st.borderStrong).
						Placeholder("点击右侧选择本地文件夹…").Label("本机相册目录")
				}
				subtleBtn(c, st, "浏览其他…", a.Picking, a.PickCustomSyncLocalDir)
			})
		})

		// Row 2: Remote Drive folder name + Sync mode
		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "Google Drive 远程目录（位于 "+gdrive.DefaultRootFolderName+" 下）").
					FontSize(11.5).FontWeight(550).TextColor(st.textSecondary).SingleLine().TruncateMiddle()
				ui.TextInput(c.Key("add-pair-remote-input"), &sy.AddPairRemote).FillWidth().Height(32).Padding(0, 9).Radius(7).
					Background(st.surfaceMuted).Border(1, st.borderStrong).
					Placeholder("例如 A7C-Archive").Label("Google Drive 远程目录名").
					OnChange(func() { sy.AddPairErr = "" })
			})
			ui.Column(c).Width(148).Shrink(0).Gap(5).Children(func() {
				ui.Text(c, "同步模式").FontSize(11.5).FontWeight(550).TextColor(st.textSecondary).SingleLine()
				modeLbl := sy.AddPairMode.Label()
				ui.Select(c.Key("add-pair-mode-select"), &modeLbl, syncModeLabels).FillWidth().
					Border(1, st.borderStrong).Label("同步模式").
					OnChange(func() { sy.AddPairMode = syncModeFromLabel(modeLbl) })
			})
		})

		// Quick-pick existing remote folders discovered on Google Drive (great for secondary devices!)
		if len(sy.RemoteFolders) > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "云端已有目录：").FontSize(11).TextColor(st.textMuted).Shrink(0).SingleLine()
				for _, rf := range sy.RemoteFolders {
					folderName := rf.Name
					active := sy.AddPairRemote == folderName
					chip := ui.ButtonBase(c.Key("rf-"+rf.ID)).Padding(2.5, 8).Radius(999).Cursor(ui.CursorPointer).
						Label(folderName).OnClick(func() { sy.AddPairRemote = folderName })
					bg := st.surfaceMuted
					fg := st.textSecondary
					bdr := st.divider
					if active {
						bg = st.cobalt.Alpha(0.14)
						fg = st.cobalt
						bdr = st.cobalt.Alpha(0.45)
					} else if chip.Hovered() {
						bg = st.hoverBg
						fg = st.textPrimary
					}
					chip.Background(bg).Border(1, bdr).Children(func() {
						ui.Text(c, folderName).FontSize(11).FontWeight(550).TextColor(fg).SingleLine()
					})
				}
			})
		}

		if sy.AddPairErr != "" {
			ui.Text(c, sy.AddPairErr).FontSize(11.5).TextColor(st.danger)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			subtleBtn(c, st, "取消", false, a.CancelAddSyncPair)
			primarySquareBtn(c, st, "确认绑定", false, a.ConfirmAddSyncPair)
		})
	})
}

func syncPairRow(a *state.Browser, c *ui.Context, st sheetStyle, pair ldsync.SyncPair, currentRoot string) {
	isCurrent := currentRoot != "" && filepath.Clean(pair.LocalRoot) == currentRoot
	ps, hasStatus := a.PairStatusFor(pair.ID)

	bdr := st.divider
	if isCurrent {
		bdr = st.cobalt.Alpha(0.42)
	}

	ui.Column(c.Key("pair-"+pair.ID)).FillWidth().Padding(10, 12).Radius(10).Gap(7).
		Background(st.surface).Border(1, bdr).Children(func() {
		// Top Row: Local <-> Remote + Mode Select + Switch + Delete
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, filepath.Base(pair.LocalRoot)).FontSize(12.5).FontWeight(600).TextColor(st.textPrimary).SingleLine()
					if isCurrent {
						ui.Box(c).Padding(1.5, 6).Radius(999).Background(st.cobalt.Alpha(0.14)).Shrink(0).Children(func() {
							ui.Text(c, "当前相册").FontSize(10).FontWeight(600).TextColor(st.cobalt).SingleLine()
						})
					}
					ui.Text(c, "↔").FontSize(11.5).TextColor(st.textFaint).SingleLine()
					remoteDisplay := gdrive.DefaultRootFolderName + " / " + pair.RemoteRootName
					ui.Text(c, remoteDisplay).FontSize(11.5).FontWeight(550).TextColor(st.cobalt).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
				})
				ui.Text(c, pair.LocalRoot).FontSize(10.5).TextColor(st.textMuted).SingleLine().TruncateMiddle().Tooltip(pair.LocalRoot)
			})

			modeLbl := pair.Mode.Label()
			pairID := pair.ID
			ui.Select(c.Key("mode-"+pair.ID), &modeLbl, syncModeLabels).Width(116).Shrink(0).
				Border(1, st.borderStrong).Label("目录同步模式").
				OnChange(func() { a.SetSyncPairMode(pairID, syncModeFromLabel(modeLbl)) })

			enabled := pair.Enabled
			ui.Switch(c.Key("en-"+pair.ID), &enabled).Label("启用此目录同步").
				OnChange(func() { a.ToggleSyncPairEnabled(pairID) })

			delBtn := ui.ButtonBase(c.Key("del-"+pair.ID)).Size(26, 26).Radius(7).Center().Shrink(0).
				Cursor(ui.CursorPointer).Label("移除此目录映射").Tooltip("移除此目录映射（不会删除本地或云端照片）").
				OnClick(func() { a.RemoveSyncPair(pairID) })
			if delBtn.Hovered() {
				delBtn.Background(st.dangerSoft)
			}
			delBtn.Children(func() {
				fg := st.textMuted
				if delBtn.Hovered() {
					fg = st.danger
				}
				ui.Icon(c, icons.Trash).FontSize(12.5).TextColor(fg)
			})
		})

		// Footer status line
		statusText := "等待首次同步 · 全量同步所有文件与子目录"
		statusCol := st.textMuted
		if !pair.Enabled {
			statusText = "已暂停此目录同步"
		} else if hasStatus {
			switch {
			case ps.Syncing:
				statusText = "正在同步此目录…"
				statusCol = st.cobalt
			case ps.LastError != "":
				statusText = "异常：" + ps.LastError
				statusCol = st.danger
			case !ps.LastSyncAt.IsZero():
				statusText = fmt.Sprintf("上次同步 %s · 已追踪 %d 项（全部格式）", ps.LastSyncAt.Format("15:04"), ps.TotalFiles)
			}
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, statusText).FontSize(11).TextColor(statusCol).Grow(1).MinWidth(0).SingleLine().TruncateMiddle()
			if pair.Enabled && a.SyncConnected() {
				pid := pair.ID
				textActionBtn(c, "立即同步", "立即同步此目录", st.cobalt, ps.Syncing, func() {
					a.TriggerPairSyncNow(pid)
				})
			}
		})
	})
}

func syncSafetyAndNetworkCard(a *state.Browser, c *ui.Context, st sheetStyle) {
	sy := &a.Sync

	ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
		Background(st.surfaceMuted).Border(1, st.divider).Children(func() {
		// Safe delete switch
		safeDel := sy.Config.SafeDelete
		cullSwitchRow(c, st, "删除保护（安全模式）", "开启后本地删除不会删除 Google Drive 云端原件；云端删除时将本机文件移入系统废纸篓", &safeDel, func() {
			a.SetSyncSafeDelete(safeDel)
		})

		ui.Box(c).FillWidth().Height(1).Background(st.divider)

		// Network Proxy
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "网络代理").FontSize(12.5).FontWeight(600).TextColor(st.textPrimary).SingleLine()
					ui.Text(c, "支持跟随 macOS 系统代理或自定义 HTTP / SOCKS5 代理").FontSize(11.5).TextColor(st.textMuted).SingleLine()
				})
				pLbl := proxyModeLabel(sy.Config.Proxy.Mode)
				ui.Select(c.Key("sync-proxy-mode"), &pLbl, proxyModeLabels).Width(134).Shrink(0).
					Border(1, st.borderStrong).Label("网络代理模式").
					OnChange(func() { a.SetSyncProxy(proxyModeFromLabel(pLbl), sy.Config.Proxy.Address) })
			})

			if sy.Config.Proxy.Mode == ldsync.ProxyCustom {
				proxyInput := ui.TextInput(c.Key("sync-proxy-addr"), &sy.Config.Proxy.Address).FillWidth().Height(32).Padding(0, 10).Radius(8).
					Background(st.surface).Border(1, st.borderStrong).
					Placeholder("http://127.0.0.1:7890 或 socks5://127.0.0.1:7891").Label("自定义代理地址").
					OnSubmit(func() { a.SetSyncProxy(ldsync.ProxyCustom, sy.Config.Proxy.Address) })
				if proxyInput.FocusLeft() {
					a.SetSyncProxy(ldsync.ProxyCustom, sy.Config.Proxy.Address)
				}
			}

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				msg := sy.ProxyTestMsg
				col := st.textMuted
				if msg == "" {
					msg = "点击「测试连接」验证当前代理与 Google Drive API 的连通性"
				} else if sy.ProxyTestOK {
					col = st.emerald
				} else if !sy.ProxyTesting {
					col = st.danger
				}
				ui.Text(c, msg).FontSize(11.5).TextColor(col).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().Tooltip(msg)
				testLbl := "测试连接"
				if sy.ProxyTesting {
					testLbl = "检测中…"
				}
				subtleBtn(c, st, testLbl, sy.ProxyTesting, a.TestSyncProxy)
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(st.divider)

		// Concurrency & Chunk size
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Children(func() {
				ui.Text(c, "上传并发数").FontSize(12).TextColor(st.textSecondary).SingleLine()
				concLbl := fmt.Sprintf("%d 路并发", sy.Config.UploadConcurrency)
				concOpts := []string{"1 路并发", "2 路并发", "3 路并发", "4 路并发"}
				ui.Select(c.Key("sync-conc"), &concLbl, concOpts).Width(104).
					Border(1, st.borderStrong).Label("上传并发数").
					OnChange(func() {
						switch concLbl {
						case "1 路并发":
							a.SetSyncUploadConcurrency(1)
						case "3 路并发":
							a.SetSyncUploadConcurrency(3)
						case "4 路并发":
							a.SetSyncUploadConcurrency(4)
						default:
							a.SetSyncUploadConcurrency(2)
						}
					})
			})

			ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Justify(ui.End).Children(func() {
				ui.Text(c, "断点分块大小").FontSize(12).TextColor(st.textSecondary).SingleLine()
				chunkLbl := fmt.Sprintf("%d MiB", sy.Config.ChunkSizeMB)
				chunkOpts := []string{"8 MiB", "16 MiB"}
				ui.Select(c.Key("sync-chunk"), &chunkLbl, chunkOpts).Width(96).
					Border(1, st.borderStrong).Label("断点分块大小").
					OnChange(func() {
						if chunkLbl == "16 MiB" {
							a.SetSyncChunkSizeMB(16)
						} else {
							a.SetSyncChunkSizeMB(8)
						}
					})
			})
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

func oauthSetupHoverCard(c *ui.Context, st sheetStyle, anchor ui.Element) {
	ui.Overlay(c, func() {
		tint := st.surface.Alpha(0.96)
		ui.Column(c.Key("oauth-help-overlay")).Absolute().Width(356).Padding(13, 14).Radius(12).Gap(7).
			PassThrough().Role(ui.RoleTooltip).
			AttachTo(anchor, ui.AnchorTopLeft, ui.AnchorBottomLeft).Margin(6, 0, 0, 0).
			Material(glass.Glass{Tint: tint, Clarity: 0.08}).
			Border(1, st.borderStrong).
			Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, 0.36)).
			Children(func() {
				ui.Text(c, "如何获取 Google OAuth 客户端凭据（免费）").
					FontSize(12).FontWeight(650).TextColor(st.textPrimary).SingleLine()
				ui.Box(c).FillWidth().Height(1).Background(st.divider)
				oauthGuideStep(c, st, "1", "打开 console.cloud.google.com，新建或选择项目，在「API 和服务 → 库」启用 Google Drive API。")
				oauthGuideStep(c, st, "2", "在「OAuth 同意屏幕」选 External（外部），填写应用名称，并在 Test users 中添加你的 Google 邮箱。")
				oauthGuideStep(c, st, "3", "在「凭据 → 创建凭据 → OAuth 客户端 ID」选择「桌面应用（Desktop app）」，将生成的 Client ID 与 Client Secret 填到此处即可。")
				ui.Text(c, "提示：个人自用无需提交审核；其他设备填写同一组凭据即可直接互通。").
					FontSize(10.5).TextColor(st.textMuted)
			})
	})
}

func oauthGuideStep(c *ui.Context, st sheetStyle, num, text string) {
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(7).Children(func() {
		ui.Box(c).Size(16, 16).Radius(999).Center().Shrink(0).Margin(1, 0, 0, 0).
			Background(st.cobalt.Alpha(0.16)).Children(func() {
			ui.Text(c, num).FontSize(10).FontWeight(700).TextColor(st.cobalt).SingleLine()
		})
		ui.Text(c, text).FontSize(11).TextColor(st.textSecondary).Grow(1).MinWidth(0)
	})
}

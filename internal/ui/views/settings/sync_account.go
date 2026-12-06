package settings

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/format"
	"lightdesk/internal/ui/icons"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func syncAccountCard(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	sy := &a.Sync
	acct := sy.Config.Account
	connected := a.SyncConnected()

	ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
		Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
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
					Background(st.Cobalt).Children(func() {
					ui.Text(c, initial).FontSize(13).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, name).FontSize(13.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine().TruncateMiddle()
						ui.Box(c).Padding(1.5, 7).Radius(999).Background(st.Emerald.Alpha(0.14)).Shrink(0).Children(func() {
							ui.Text(c, "已连接").FontSize(10).FontWeight(600).TextColor(st.Emerald).SingleLine()
						})
					})
					sub := acct.Email
					if sub == "" {
						sub = "Google Drive · drive.file 最小权限"
					} else {
						sub += " · Google Drive（drive.file）"
					}
					ui.Text(c, sub).FontSize(11.5).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
				})
				syncBusy := a.SyncIndicatorVisible() || sy.Snapshot.Phase == ldsync.PhaseSyncing
				components.SubtleButton(c, st, "立即同步", syncBusy || a.SyncEnabledPairCount() == 0, a.TriggerSyncNow)
				components.SubtleButton(c, st, "退出登录", sy.AuthBusy, a.SignOutGoogleDrive)
			})

			if acct.QuotaLimit > 0 {
				ratio := min(1.0, max(0.0, float64(acct.QuotaUsed)/float64(acct.QuotaLimit)))
				pct := int(ratio * 100)
				ui.Column(c).FillWidth().Gap(5).Children(func() {
					ui.Box(c).FillWidth().Height(5).Radius(999).Background(st.Divider).Clip().Children(func() {
						ui.Box(c).WidthPercent(float32(ratio * 100)).FillHeight().Radius(999).Background(st.Cobalt)
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("云端已用 %s / %s（%d%%）", format.Bytes(acct.QuotaUsed), format.Bytes(acct.QuotaLimit), pct)).
							FontSize(11).TextColor(st.TextMuted).Grow(1).SingleLine()
						refreshLbl := "刷新云端目录"
						if sy.LoadingFolders {
							refreshLbl = "刷新中…"
						}
						components.TextActionButton(c, refreshLbl, "刷新云端目录", st.Cobalt, sy.LoadingFolders, a.RefreshSyncAccountAndFolders)
					})
				})
			}
		} else {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Box(c).Size(34, 34).Radius(10).Center().Shrink(0).
					Background(st.Cobalt.Alpha(0.14)).Children(func() {
					ui.Icon(c, icons.Cloud).FontSize(17).TextColor(st.Cobalt)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "Google Drive 云盘账号").FontSize(13.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
					ui.Text(c, "使用 OAuth 2.0 PKCE 安全登录，仅访问 "+a.SyncRootFolderName()+" 同步目录").
						FontSize(11.5).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
				})
				loginLbl := "登录 Google 账号"
				if sy.AuthBusy {
					loginLbl = "等待浏览器授权…"
				}
				components.PrimarySquareButton(c, st, loginLbl, sy.AuthBusy, a.SignInGoogleDrive)
			})
		}

		// OAuth Desktop Client ID / Secret configuration
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			toggleLbl := "展开配置 OAuth 客户端凭据"
			toggleCol := st.Cobalt
			if sy.OAuthConfigOpen {
				toggleLbl = "收起 OAuth 客户端凭据"
				toggleCol = st.TextSecondary
			} else if sy.Config.OAuthClientID != "" {
				toggleLbl = "已使用自定义 OAuth Client ID（点击修改）"
				toggleCol = st.TextMuted
			} else if a.SyncHasDefaultCredentials() {
				toggleLbl = "自定义 OAuth 客户端凭据（已内置默认，可选）"
				toggleCol = st.TextMuted
			}
			toggleBtn := ui.ButtonBase(c.Key("toggle-oauth-creds")).Padding(3, 7).Radius(6).
				AlignItems(ui.Center).Gap(4).Cursor(ui.CursorPointer).
				Label("展开或收起 OAuth 凭据配置").
				OnClick(func() { sy.OAuthConfigOpen = !sy.OAuthConfigOpen })
			if toggleBtn.Hovered() {
				toggleBtn.Background(st.HoverBg)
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
			helpBg := st.Surface
			helpBdr := st.BorderStrong
			helpFg := st.TextMuted
			if helpHovered {
				helpBg = st.Cobalt.Alpha(0.16)
				helpBdr = st.Cobalt.Alpha(0.55)
				helpFg = st.Cobalt
			}
			helpBtn.Background(helpBg).Border(1, helpBdr).Transition(theme.ColorEase).Children(func() {
				ui.Text(c, "?").FontSize(11).FontWeight(700).TextColor(helpFg).SingleLine()
			})
			if helpHovered {
				oauthSetupHoverCard(c, st, helpBtn)
			}

			ui.Box(c).Grow(1)
			if sy.Config.DeviceName != "" {
				ui.Text(c, "本机标识："+sy.Config.DeviceName).FontSize(11).TextColor(st.TextFaint).SingleLine()
			}
		})

		if sy.OAuthConfigOpen {
			ui.Column(c.Key("oauth-creds-drawer")).FillWidth().Padding(10, 12).Radius(9).Gap(8).
				Background(st.Surface).Border(1, st.Divider).Transition(theme.CollapseMotion).Children(func() {
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, "OAuth Client ID（桌面应用）").FontSize(11.5).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
						cid := ui.TextInput(c.Key("gdrive-client-id"), &sy.Config.OAuthClientID).FillWidth().Height(32).Padding(0, 9).Radius(7).
							Background(st.SurfaceMuted).Border(1, st.BorderStrong).
							Placeholder("xxx.apps.googleusercontent.com").Label("OAuth Client ID").
							OnSubmit(func() { a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret) })
						if cid.FocusLeft() {
							a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret)
						}
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, "Client Secret（按需填写）").FontSize(11.5).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
						sec := ui.TextInput(c.Key("gdrive-client-secret"), &sy.Config.OAuthClientSecret).FillWidth().Height(32).Padding(0, 9).Radius(7).
							Background(st.SurfaceMuted).Border(1, st.BorderStrong).Password().
							Placeholder("GOCSPX-…").Label("OAuth Client Secret").
							OnSubmit(func() { a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret) })
						if sec.FocusLeft() {
							a.SaveSyncOAuthCredentials(sy.Config.OAuthClientID, sy.Config.OAuthClientSecret)
						}
					})
				})
				ui.Text(c, "留空将直接使用 Lightdesk 内置的默认 Google OAuth 凭据；如需使用独立配额，可在此覆盖或通过环境变量 LIGHTDESK_GDRIVE_CLIENT_ID / LIGHTDESK_GDRIVE_CLIENT_SECRET 提供。").
					FontSize(11).TextColor(st.TextMuted)
			})
		}

		if sy.AuthErr != "" {
			ui.Row(c).FillWidth().Padding(8, 10).Radius(8).Background(st.DangerSoft).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(12).TextColor(st.Danger).Shrink(0)
				ui.Text(c, sy.AuthErr).FontSize(11.5).TextColor(st.Danger).Grow(1).MinWidth(0)
			})
		}
	})
}

func oauthSetupHoverCard(c *ui.Context, st components.SheetStyle, anchor ui.Element) {
	ui.Overlay(c, func() {
		tint := st.Surface.Alpha(0.96)
		ui.Column(c.Key("oauth-help-overlay")).Absolute().Width(356).Padding(13, 14).Radius(12).Gap(7).
			PassThrough().Role(ui.RoleTooltip).
			AttachTo(anchor, ui.AnchorTopLeft, ui.AnchorBottomLeft).Margin(6, 0, 0, 0).
			Material(glass.Glass{Tint: tint, Clarity: 0.08}).
			Border(1, st.BorderStrong).
			Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, 0.36)).
			Children(func() {
				ui.Text(c, "如何获取 Google OAuth 客户端凭据（免费）").
					FontSize(12).FontWeight(650).TextColor(st.TextPrimary).SingleLine()
				ui.Box(c).FillWidth().Height(1).Background(st.Divider)
				oauthGuideStep(c, st, "1", "打开 console.cloud.google.com，新建或选择项目，在「API 和服务 → 库」启用 Google Drive API。")
				oauthGuideStep(c, st, "2", "在「OAuth 同意屏幕」选 External（外部），填写应用名称，并在 Test users 中添加你的 Google 邮箱。")
				oauthGuideStep(c, st, "3", "在「凭据 → 创建凭据 → OAuth 客户端 ID」选择「桌面应用（Desktop app）」，将生成的 Client ID 与 Client Secret 填到此处即可。")
				ui.Text(c, "提示：个人自用无需提交审核；其他设备填写同一组凭据即可直接互通。").
					FontSize(10.5).TextColor(st.TextMuted)
			})
	})
}

func oauthGuideStep(c *ui.Context, st components.SheetStyle, num, text string) {
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(7).Children(func() {
		ui.Box(c).Size(16, 16).Radius(999).Center().Shrink(0).Margin(1, 0, 0, 0).
			Background(st.Cobalt.Alpha(0.16)).Children(func() {
			ui.Text(c, num).FontSize(10).FontWeight(700).TextColor(st.Cobalt).SingleLine()
		})
		ui.Text(c, text).FontSize(11).TextColor(st.TextSecondary).Grow(1).MinWidth(0)
	})
}

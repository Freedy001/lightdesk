package settings

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/state"
)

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
// It links to the standalone dialog when conflicts need attention.
func syncSettingsTab(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	ui.Column(c).FillWidth().Gap(14).Children(func() {
		syncAccountCard(a, c, st)
		if count := a.SyncConflictCount(); count > 0 {
			label := fmt.Sprintf("处理 %d 项同步冲突", count)
			components.TextActionButton(c, label, "前往处理冲突", st.Amber, false, a.OpenSyncConflictDialog)
		}
		syncPairsCard(a, c, st)
		syncSafetyAndNetworkCard(a, c, st)
		syncDevicesCard(a, c, st)
	})
}

func syncSafetyAndNetworkCard(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	sy := &a.Sync

	ui.Column(c).FillWidth().Padding(14, 16).Radius(12).Gap(12).
		Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
		// Safe delete switch
		safeDel := sy.Config.SafeDelete
		cullSwitchRow(c, st, "删除保护（安全模式）", "开启后本地删除不会删除 Google Drive 云端原件；云端删除时将本机文件移入系统废纸篓", &safeDel, func() {
			a.SetSyncSafeDelete(safeDel)
		})

		ui.Box(c).FillWidth().Height(1).Background(st.Divider)

		// Network Proxy
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "网络代理").FontSize(12.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
					ui.Text(c, "支持跟随 macOS 系统代理或自定义 HTTP / SOCKS5 代理").FontSize(11.5).TextColor(st.TextMuted).SingleLine()
				})
				pLbl := proxyModeLabel(sy.Config.Proxy.Mode)
				ui.Select(c.Key("sync-proxy-mode"), &pLbl, proxyModeLabels).Width(134).Shrink(0).
					Border(1, st.BorderStrong).Label("网络代理模式").
					OnChange(func() { a.SetSyncProxy(proxyModeFromLabel(pLbl), sy.Config.Proxy.Address) })
			})

			if sy.Config.Proxy.Mode == ldsync.ProxyCustom {
				proxyInput := ui.TextInput(c.Key("sync-proxy-addr"), &sy.Config.Proxy.Address).FillWidth().Height(32).Padding(0, 10).Radius(8).
					Background(st.Surface).Border(1, st.BorderStrong).
					Placeholder("http://127.0.0.1:7890 或 socks5://127.0.0.1:7891").Label("自定义代理地址").
					OnSubmit(func() { a.SetSyncProxy(ldsync.ProxyCustom, sy.Config.Proxy.Address) })
				if proxyInput.FocusLeft() {
					a.SetSyncProxy(ldsync.ProxyCustom, sy.Config.Proxy.Address)
				}
			}

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				msg := sy.ProxyTestMsg
				col := st.TextMuted
				if msg == "" {
					msg = "点击「测试连接」验证当前代理与 Google Drive API 的连通性"
				} else if sy.ProxyTestOK {
					col = st.Emerald
				} else if !sy.ProxyTesting {
					col = st.Danger
				}
				ui.Text(c, msg).FontSize(11.5).TextColor(col).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().Tooltip(msg)
				testLbl := "测试连接"
				if sy.ProxyTesting {
					testLbl = "检测中…"
				}
				components.SubtleButton(c, st, testLbl, sy.ProxyTesting, a.TestSyncProxy)
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(st.Divider)

		// Concurrency & Chunk size
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Children(func() {
				ui.Text(c, "上传并发数").FontSize(12).TextColor(st.TextSecondary).SingleLine()
				concLbl := fmt.Sprintf("%d 路并发", sy.Config.UploadConcurrency)
				concOpts := []string{"1 路并发", "2 路并发", "3 路并发", "4 路并发"}
				ui.Select(c.Key("sync-conc"), &concLbl, concOpts).Width(104).
					Border(1, st.BorderStrong).Label("上传并发数").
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
				ui.Text(c, "断点分块大小").FontSize(12).TextColor(st.TextSecondary).SingleLine()
				chunkLbl := fmt.Sprintf("%d MiB", sy.Config.ChunkSizeMB)
				chunkOpts := []string{"8 MiB", "16 MiB"}
				ui.Select(c.Key("sync-chunk"), &chunkLbl, chunkOpts).Width(96).
					Border(1, st.BorderStrong).Label("断点分块大小").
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

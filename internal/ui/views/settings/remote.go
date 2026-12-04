package settings

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func remoteServiceTab(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Search
	r := &s.DraftConfig.Remote

	// Base URL & Model / API Key
	ui.Column(c).FillWidth().Gap(12).Padding(14).Radius(12).
		Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "服务地址（OpenAI / Ollama 兼容接口）").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).Grow(1).SingleLine()
				if s.RemoteDims > 0 {
					ui.Text(c, fmt.Sprintf("%d 维", s.RemoteDims)).FontSize(11).FontWeight(600).TextColor(st.Emerald).SingleLine()
				}
			})
			urlInput := ui.TextInput(c.Key("remote-url"), &r.BaseURL).FillWidth().Height(34).Padding(0, 10).Radius(8).
				Background(st.Surface).Border(1, st.BorderStrong).
				Placeholder("http://127.0.0.1:11434/v1").Label("外部服务地址").
				OnChange(a.MarkRemoteDirty).
				OnSubmit(a.ApplyRemoteSettings)
			if urlInput.FocusLeft() && s.RemoteDirty() {
				a.ApplyRemoteSettings()
			}
		})

		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "召回模型名").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
				embedInput := ui.TextInput(c.Key("remote-embed"), &r.EmbedModel).FillWidth().Height(34).Padding(0, 10).Radius(8).
					Background(st.Surface).Border(1, st.BorderStrong).
					Placeholder("qwen3-vl-embedding:2b").Label("召回模型名").
					OnChange(a.MarkRemoteDirty).
					OnSubmit(a.ApplyRemoteSettings)
				if embedInput.FocusLeft() && s.RemoteDirty() {
					a.ApplyRemoteSettings()
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "API Key（本机可留空）").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
				keyInput := ui.TextInput(c.Key("remote-key"), &r.APIKey).FillWidth().Height(34).Padding(0, 10).Radius(8).Password().
					Background(st.Surface).Border(1, st.BorderStrong).
					Placeholder("sk-…").Label("外部服务 API Key").
					OnChange(a.MarkRemoteDirty).
					OnSubmit(a.ApplyRemoteSettings)
				if keyInput.FocusLeft() && s.RemoteDirty() {
					a.ApplyRemoteSettings()
				}
			})
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			msg := s.RemoteTestMsg
			col := st.TextMuted
			if msg == "" {
				msg = "点击「测试连接」验证接口并自动探测向量维度"
			} else if s.RemoteTestOK {
				col = st.Emerald
			} else if !s.RemoteTesting {
				col = st.Danger
			}
			ui.Text(c, msg).FontSize(11.5).TextColor(col).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().Tooltip(msg)
			btnLbl := "测试连接"
			if s.RemoteTesting {
				btnLbl = "检测中…"
			}
			components.SubtleButton(c, st, btnLbl, s.RemoteTesting || strings.TrimSpace(r.BaseURL) == "", a.TestRemoteConnection)
		})
	})

	// Optional External Rerank
	ui.Column(c).FillWidth().Gap(10).Padding(14).Radius(12).
		Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "启用外部精排接口（可选）").FontSize(12.5).FontWeight(600).TextColor(st.TextPrimary).SingleLine()
				ui.Text(c, "兼容 /v1/rerank 格式；关闭则直接按向量相似度排序").FontSize(11.5).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
			})
			ui.Switch(c, &r.RerankEnabled).Label("启用外部精排接口").OnChange(a.ApplyRemoteSettings)
		})
		if r.RerankEnabled {
			ui.Row(c.Key("remote-rerank-fields")).FillWidth().Gap(10).Transition(theme.CollapseMotion).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
					ui.Text(c, "精排地址（留空复用上方地址）").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
					rrURLInput := ui.TextInput(c.Key("remote-rr-url"), &r.RerankURL).FillWidth().Height(34).Padding(0, 10).Radius(8).
						Background(st.Surface).Border(1, st.BorderStrong).
						Placeholder("http://192.168.1.50:8081/v1/rerank").Label("外部精排地址").
						OnChange(a.MarkRemoteDirty).
						OnSubmit(a.ApplyRemoteSettings)
					if rrURLInput.FocusLeft() && s.RemoteDirty() {
						a.ApplyRemoteSettings()
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
					ui.Text(c, "精排模型名").FontSize(12).FontWeight(550).TextColor(st.TextSecondary).SingleLine()
					rrModelInput := ui.TextInput(c.Key("remote-rr-model"), &r.RerankModel).FillWidth().Height(34).Padding(0, 10).Radius(8).
						Background(st.Surface).Border(1, st.BorderStrong).
						Placeholder("qwen3-vl-reranker:2b").Label("外部精排模型名").
						OnChange(a.MarkRemoteDirty).
						OnSubmit(a.ApplyRemoteSettings)
					if rrModelInput.FocusLeft() && s.RemoteDirty() {
						a.ApplyRemoteSettings()
					}
				})
			})
		}
	})

	note := "本机或局域网地址仅发送最长边 512px 的预览图用于计算向量，原件始终保留在本地且只读。"
	if !search.IsLocalNetworkURL(r.BaseURL) {
		note = "公网服务地址：建库与搜索会将最长边 512px 的压缩图与查询描述发往该服务商，请确认隐私策略。"
	}
	ui.Text(c, note).FontSize(11.5).TextColor(st.TextMuted)
}

package settings

import (
	"github.com/egoist/mygo/ui"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/state"
)

func environmentTab(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Search
	ui.Column(c).FillWidth().Children(func() {
		exifStatus, exifCol := "可用", st.Emerald
		if !a.Exiftool {
			exifStatus, exifCol = "未找到", st.Amber
		}
		envRow(c, st, "ExifTool 元数据引擎", "解析 RAW 与 JPEG 拍摄时间及相机参数", exifStatus, exifCol)

		ui.Box(c).FillWidth().Height(1).Background(st.Divider)

		rtStatus, rtCol := "已就绪", st.Emerald
		if !s.RuntimeReady {
			rtStatus, rtCol = "首次启用自动下载", st.TextMuted
		}
		envRow(c, st, "本地推理运行时", "由应用自动维护与本机芯片匹配的 llama-server", rtStatus, rtCol)
	})
}

func envRow(c *ui.Context, st components.SheetStyle, title, sub, status string, statusCol ui.Color) {
	ui.Row(c).FillWidth().Padding(14, 2).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(550).TextColor(st.TextPrimary).SingleLine()
			ui.Text(c, sub).FontSize(12).TextColor(st.TextMuted).SingleLine().TruncateMiddle()
		})
		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
			ui.Box(c).Size(6.5, 6.5).Radius(999).Background(statusCol)
			ui.Text(c, status).FontSize(12).FontWeight(550).TextColor(statusCol).SingleLine()
		})
	})
}

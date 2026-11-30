package results

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func SearchDialog(a *state.Browser, c *ui.Context, t *ui.Theme, p theme.Palette) {
	s := &a.Search
	glassDialog(c, &s.DetailsOpen, 490, "照片索引与模型", p, nil, func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			ui.Text(c, "照片索引与模型").FontSize(18).Bold()
			ui.Text(c, s.IndexLabel()).FontSize(13).Role(ui.RoleStatus)
			if s.Index.Enabled && s.Index.Total > 0 {
				ui.Progress(c, float64(s.Index.Ready+s.Index.Failed)/float64(s.Index.Total)).FillWidth()
			}
			if s.Index.Failed > 0 {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("%d 张照片无法解码", s.Index.Failed)).FontSize(12).TextColor(t.TextMuted)
					ui.Button(c, "重试失败照片").Disabled(s.Indexing || s.Offline || s.Pressure != platform.MemoryNormal).
						OnClick(a.RetrySearchIndex)
				})
			}
			if s.IndexErr != "" {
				ui.Text(c, s.IndexErr).FontSize(12).TextColor(t.Danger)
			}
			if s.ModelDir == "" {
				ui.Text(c, "请选择包含 lightdesk-models.json 的本地模型包。照片与描述在本机处理。").
					FontSize(12).TextColor(t.TextMuted)
			} else {
				ui.Text(c, s.ModelDir).FontSize(12).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Tooltip(s.ModelDir)
			}
			if s.ModelErr != "" {
				ui.Text(c, s.ModelErr).FontSize(12).TextColor(t.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				label := "导入模型包"
				if s.HasModel() {
					label = "更换模型包"
				}
				ui.Button(c, label).Disabled(s.LoadingModel || a.Picking).OnClick(a.PickSearchModel)
				ui.Button(c, "完成").OnClick(func() { s.DetailsOpen = false })
			})
		})
	})
}

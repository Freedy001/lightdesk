package settings

import (
	"time"

	"github.com/egoist/mygo/ui"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/components"
	"lightdesk/internal/ui/state"
)

func syncDevicesCard(a *state.Browser, c *ui.Context, st components.SheetStyle) {
	s := &a.Sync
	connected := a.SyncConnected()
	localKey := ldsync.DeviceKey(s.Config.DeviceID)
	ui.Column(c.Key("sync-devices")).FillWidth().Padding(14, 16).Radius(12).Gap(9).
		Background(st.SurfaceMuted).Border(1, st.Divider).Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "同步设备").FontSize(13.5).FontWeight(600).TextColor(st.TextPrimary).Grow(1).SingleLine()
			if connected {
				label := "刷新设备"
				if s.LoadingDevices {
					label = "刷新中…"
				}
				components.TextActionButton(c, label, "刷新设备", st.Cobalt, s.LoadingDevices || s.AuthBusy, a.RefreshSyncDevices)
			}
		})
		if s.DeviceError != "" {
			ui.Text(c, s.DeviceError).FontSize(11.5).TextColor(st.Danger).MinWidth(0)
		}
		if len(s.Devices) == 0 && s.DeviceError == "" {
			msg := "尚无已登记设备"
			switch {
			case !connected:
				msg = "登录 Google Drive 后查看设备"
			case s.LoadingDevices:
				msg = "正在读取同步设备…"
			}
			ui.Text(c, msg).FontSize(11.5).TextColor(st.TextMuted)
		}
		for _, device := range s.Devices {
			ui.Box(c).FillWidth().Height(1).Background(st.Divider)
			ui.Column(c.Key(device.Key)).FillWidth().Gap(2).Children(func() {
				ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
					ui.Text(c, device.Name).FontSize(12.5).FontWeight(600).TextColor(st.TextPrimary).
						MinWidth(0).SingleLine().TruncateMiddle().Tooltip(device.Name)
					if device.Key == localKey {
						ui.Text(c, "本机").FontSize(11).FontWeight(600).TextColor(st.Cobalt).Shrink(0).SingleLine()
					}
				})
				registered := "登记时间 " + syncDeviceTime(device.RegisteredAt)
				lastSync := "尚未同步"
				if !device.LastSyncAt.IsZero() {
					lastSync = "最近成功同步 " + syncDeviceTime(device.LastSyncAt)
				}
				ui.Text(c, registered+" · "+lastSync).FontSize(11.5).TextColor(st.TextMuted).MinWidth(0)
			})
		}
	})
}

func syncDeviceTime(at time.Time) string {
	if at.IsZero() {
		return "未知"
	}
	return at.Local().Format("2006-01-02 15:04")
}

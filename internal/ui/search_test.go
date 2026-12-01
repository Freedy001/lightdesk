package ui

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func TestSingleRowToolbarSettingsBarAndModal(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.SetLibrary(server.Result{Root: t.TempDir()})
	view := ui.NewTester(rootView(browser), 1200, 720)

	// Legacy tier onboarding & bulky top model chip must no longer exist.
	for _, removed := range []string{"按文件名", "按内容", "模型与索引", "一键启用推荐", "切换档位 / 外部服务"} {
		if _, ok := view.Find(removed); ok {
			t.Fatalf("removed control %q should not be rendered", removed)
		}
	}

	// Single-row top command bar controls must fit cleanly at both minimum and desktop widths.
	for _, width := range []int{860, 1400} {
		view.SetSize(width, 640)
		for _, name := range []string{"描述照片", "切换外观", "创建文件夹", "复制所选"} {
			rect, ok := view.Find(name)
			if !ok || rect.W <= 0 || rect.X < state.SidebarWidth || rect.X+rect.W > float32(width) {
				t.Fatalf("%d DIP: %q missing or clipped: %+v", width, name, rect)
			}
		}
		// Settings bar must live in the bottom-left sidebar rail.
		settingsRect, ok := view.Find("设置")
		if !ok || settingsRect.W <= 0 || settingsRect.X+settingsRect.W > state.SidebarWidth+2 || settingsRect.Y < 520 {
			t.Fatalf("%d DIP: bottom-left 设置 bar misplaced: %+v", width, settingsRect)
		}
	}

	// Cmd+F focuses the unified description search input directly.
	view.Key(ui.Cmd, ui.KeyF)
	view.Type("雪山日出")
	if browser.Search.Draft != "雪山日出" {
		t.Fatalf("search shortcut did not focus description input: got %q", browser.Search.Draft)
	}

	// Clicking bottom-left Settings opens the redesigned modal.
	if err := view.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !browser.Search.DetailsOpen {
		t.Fatal("settings modal did not open")
	}

	// Verify no tier recommendations and no user-editable model storage path exist.
	for _, forbidden := range []string{"轻量快速", "均衡", "高精度", "召回模型档位", "模型存储位置", "更改目录…"} {
		if view.HasText(forbidden) {
			t.Fatalf("forbidden legacy text %q found in settings modal", forbidden)
		}
	}
	if !view.HasText("模型由应用统一托管，无需手动管理存储目录") {
		t.Fatal("missing managed model storage footer note")
	}

	// Left (召回模型) and right (二次精排) rectangular upload plates sit side-by-side with equal width.
	embedRect, ok := view.Find("召回模型上传区")
	if !ok || embedRect.W <= 0 || embedRect.H < 120 {
		t.Fatalf("embed rectangular upload plate missing: %+v", embedRect)
	}
	rerankRect, ok := view.Find("精排模型上传区")
	if !ok || rerankRect.W <= 0 || rerankRect.H < 120 {
		t.Fatalf("rerank rectangular upload plate missing: %+v", rerankRect)
	}
	if embedRect.X+embedRect.W > rerankRect.X {
		t.Fatalf("expected 召回模型 on left and 二次精排 on right: embed=%+v rerank=%+v", embedRect, rerankRect)
	}
	if math.Abs(float64(embedRect.W-rerankRect.W)) > 2 {
		t.Fatalf("expected symmetrical upload plates: embed=%+v rerank=%+v", embedRect, rerankRect)
	}

	// Online download mirror switcher: selecting Hugging Face reveals required HF Token input & validation.
	if err := view.Click("Hugging Face"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.DraftConfig.Mirror != search.MirrorHuggingFace {
		t.Fatalf("mirror = %q, want huggingface", browser.Search.DraftConfig.Mirror)
	}
	if !view.HasText("Hugging Face Token") || !view.HasText("必填") {
		t.Fatal("HF mirror should display required Hugging Face Token field")
	}
	if err := view.Click("填入示例模型"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.DownloadInput == "" {
		t.Fatal("填入示例模型 did not populate download input")
	}
	if err := view.Click("开始下载"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.HFTokenErr == "" || !view.HasText(browser.Search.HFTokenErr) {
		t.Fatal("downloading from Hugging Face without token should show validation error")
	}

	// Switching back to ModelScope hides the HF Token row.
	if err := view.Click("ModelScope"); err != nil {
		t.Fatal(err)
	}
	if view.HasText("Hugging Face Token") {
		t.Fatal("HF Token field should hide when ModelScope mirror is selected")
	}

	// Environment tab shows ExifTool and local runtime status.
	if err := view.Click("环境"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.DialogTab != state.SearchTabEnv || !view.HasText("ExifTool 元数据引擎") || !view.HasText("本地推理运行时") {
		t.Fatal("environment tab did not render expected runtime diagnostics")
	}

	// The external service tab saves a manually entered remote configuration.
	if err := view.Click("外部服务"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.DialogTab != state.SearchTabRemote {
		t.Fatal("failed to switch to external service tab")
	}
	for _, label := range []string{"快捷填充预设", "Ollama（本机）", "LM Studio（本机）", "局域网 GPU 服务器", "云端 OpenAI 兼容 API"} {
		if _, ok := view.Find(label); ok {
			t.Fatalf("removed external service preset %q is still rendered", label)
		}
	}
	if _, ok := view.Find("测试连接"); !ok {
		t.Fatal("missing external service connection test")
	}
	const baseURL = "http://127.0.0.1:8080/v1"
	const embedModel = "photo-embedding-test"
	for _, field := range []struct{ label, value string }{
		{"外部服务地址", baseURL},
		{"召回模型名", embedModel},
	} {
		input, ok := view.AccessByRole(ui.RoleTextField, field.label)
		if !ok {
			t.Fatalf("missing external service field %q", field.label)
		}
		r := input.Bounds
		view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		view.Key(ui.Cmd, ui.KeyA)
		view.Type(field.value)
	}
	if err := view.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	if !browser.Search.HasModel() || browser.Search.Config.Mode != search.ModeRemote {
		t.Fatalf("remote backend did not activate from settings modal: err=%q", browser.Search.ModelErr)
	}
	if remote := browser.Search.Config.Remote; remote.BaseURL != baseURL || remote.EmbedModel != embedModel {
		t.Fatalf("manual remote settings were not saved: URL=%q model=%q", remote.BaseURL, remote.EmbedModel)
	}
	if browser.Search.DetailsOpen {
		t.Fatal("settings modal did not close after saving")
	}
}

func TestConcentricDualRingVisibilityAndPopover(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.SetLibrary(server.Result{Root: t.TempDir()})
	view := ui.NewTester(rootView(browser), 1100, 700)

	// Idle: dual-ring button must be hidden.
	if _, ok := view.Find("查看索引详情"); ok {
		t.Fatal("dual-ring indicator should be hidden when neither scan nor model indexing is active")
	}

	// Active scan + active model indexing + active model download: concentric ring button appears.
	browser.Task = "扫描照片"
	browser.Progress = server.Progress{Phase: "扫描照片", Done: 40, Total: 100}
	browser.Search.Indexing = true
	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 30, Total: 100}
	browser.Search.Downloads[search.SlotEmbed] = state.DownloadState{
		Active:     true,
		BytesDone:  42 << 20,
		BytesTotal: 100 << 20,
		SpeedBPS:   12 << 20,
		Stage:      "downloading",
	}
	view.Frame()

	ringRect, ok := view.Find("查看索引详情")
	if !ok || ringRect.W <= 0 || ringRect.X+ringRect.W > state.SidebarWidth+2 {
		t.Fatalf("concentric ring button missing or outside sidebar: %+v", ringRect)
	}

	// Clicking concentric ring opens the anchored popover showing scan, model index, and model download rows.
	if err := view.Click("查看索引详情"); err != nil {
		t.Fatal(err)
	}
	if !browser.Search.IndexPopoverOpen || !view.HasText("索引进度") ||
		!view.HasText("扫描照片") || !view.HasText("模型向量建库") || !view.HasText("模型下载") {
		t.Fatalf("index details popover missing expected rows: open=%v texts=%q", browser.Search.IndexPopoverOpen, view.Texts())
	}

	// Opening Settings modal while downloading displays the circular ring progress percentage inside the embed plate.
	browser.Search.IndexPopoverOpen = false
	browser.OpenSearchSettings()
	view.Frame()
	if !view.HasText("42%") || !view.HasText("下载中 42%") {
		t.Fatalf("settings modal plate missing circular download ring progress: %q", view.Texts())
	}
	browser.Search.DetailsOpen = false

	// When all three finish, concentric ring button and popover automatically hide.
	browser.Task = ""
	browser.Search.Indexing = false
	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 100, Total: 100}
	browser.Search.Downloads[search.SlotEmbed] = state.DownloadState{Active: false, BytesDone: 100 << 20, BytesTotal: 100 << 20, Stage: "done"}
	view.Frame()

	if browser.Search.IndexPopoverOpen {
		t.Fatal("index popover should close once tasks complete")
	}
	if _, ok := view.Find("查看索引详情"); ok {
		t.Fatal("concentric ring indicator should auto-hide once scan, indexing, and model downloads finish")
	}
}

func TestSettingsModalCloseButtonGeometry(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.SetLibrary(server.Result{Root: t.TempDir()})
	view := ui.NewTester(rootView(browser), 960, 720)
	browser.OpenSearchSettings()
	view.Frame()

	closeRect, ok := view.Find("关闭弹窗")
	if !ok || closeRect.W <= 0 || math.Abs(float64(closeRect.W-closeRect.H)) > 0.5 {
		t.Fatalf("close button should be circular (equal W and H): %+v", closeRect)
	}
	if err := view.Click("关闭弹窗"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.DetailsOpen {
		t.Fatal("close button did not dismiss settings modal")
	}
}

func TestSettingsTabSwitchAnimation(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.Theme = theme.Dark
	browser.SetLibrary(server.Result{Root: t.TempDir()})
	view := ui.NewTester(rootView(browser), 1100, 720)

	browser.OpenSearchSettings()
	view.Frame()
	view.Advance(500 * time.Millisecond)

	localTabAcc, ok := view.AccessByRole(ui.RoleTab, "本地模型")
	if !ok {
		t.Fatal("missing 本地模型 tab")
	}
	envTabAcc, ok := view.AccessByRole(ui.RoleTab, "环境")
	if !ok {
		t.Fatal("missing 环境 tab")
	}
	localTab, envTab := localTabAcc.Bounds, envTabAcc.Bounds

	// Scan the underline strip at the bottom of the tab buttons for the cobalt indicator.
	underlineBounds := func() (centerX, spanW float64) {
		t.Helper()
		img := view.Image()
		y0 := int(localTab.Y + localTab.H - 4)
		y1 := int(localTab.Y + localTab.H + 2)
		x0 := int(localTab.X) - 6
		x1 := int(envTab.X+envTab.W) + 6
		minX, maxX := x1, x0
		var sum, count float64
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				p := img.RGBAAt(x, y)
				if isCobalt(p) {
					sum += float64(x)
					count++
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
				}
			}
		}
		if count == 0 {
			t.Fatalf("cobalt settings tab underline indicator not found in y=%d..%d x=%d..%d (local=%+v env=%+v)",
				y0, y1, x0, x1, localTab, envTab)
		}
		return sum / count, float64(maxX - minX + 1)
	}

	startX, startW := underlineBounds()

	// Switch forward: 本地模型 (0) -> 环境 (2).
	if err := view.Click("环境"); err != nil {
		t.Fatal(err)
	}
	view.Advance(45 * time.Millisecond)
	midX, _ := underlineBounds()
	envRowMid, ok := view.Find("ExifTool 元数据引擎")
	if !ok {
		t.Fatal("missing environment tab content mid-transition")
	}
	view.Advance(380 * time.Millisecond)
	endX, endW := underlineBounds()
	envRowEnd, ok := view.Find("ExifTool 元数据引擎")
	if !ok {
		t.Fatal("missing environment tab content after settle")
	}

	if !(startX < midX && midX < endX) {
		t.Fatalf("settings tab underline did not slide forward: start=%.1f mid=%.1f end=%.1f", startX, midX, endX)
	}
	if !(endW < startW-10) {
		t.Fatalf("settings tab underline did not morph width from 本地模型 to 环境: startW=%.1f endW=%.1f", startW, endW)
	}
	if !(envRowMid.X > envRowEnd.X+3) {
		t.Fatalf("environment tab content did not slide in from the right: midX=%.1f settledX=%.1f", envRowMid.X, envRowEnd.X)
	}

	// Switch backward: 环境 (2) -> 外部服务 (1).
	if err := view.Click("外部服务"); err != nil {
		t.Fatal(err)
	}
	view.Advance(45 * time.Millisecond)
	backMidX, _ := underlineBounds()
	remoteMid, ok := view.Find("测试连接")
	if !ok {
		t.Fatal("missing remote tab content mid-transition")
	}
	view.Advance(380 * time.Millisecond)
	backEndX, _ := underlineBounds()
	remoteEnd, ok := view.Find("测试连接")
	if !ok {
		t.Fatal("missing remote tab content after settle")
	}

	if !(endX > backMidX && backMidX > backEndX) {
		t.Fatalf("settings tab underline did not slide backward: start=%.1f mid=%.1f end=%.1f", endX, backMidX, backEndX)
	}
	if !(remoteMid.X < remoteEnd.X-3) {
		t.Fatalf("remote tab content did not slide in from the left: midX=%.1f settledX=%.1f", remoteMid.X, remoteEnd.X)
	}

	// Keyboard arrow navigation works via TabsBase.
	view.Key(0, ui.KeyLeft)
	if browser.Search.DialogTab != state.SearchTabLocal {
		t.Fatalf("left arrow did not move back to 本地模型 tab: got %d", browser.Search.DialogTab)
	}
	view.Advance(380 * time.Millisecond)

	// ReduceMotion settles immediately without horizontal slide.
	view.SetPreferences(ui.Preferences{ReduceMotion: true})
	if err := view.Click("环境"); err != nil {
		t.Fatal(err)
	}
	immRow, ok := view.Find("ExifTool 元数据引擎")
	if !ok {
		t.Fatal("missing environment row under ReduceMotion")
	}
	view.Advance(380 * time.Millisecond)
	settledRow, _ := view.Find("ExifTool 元数据引擎")
	if math.Abs(float64(immRow.X-settledRow.X)) > 0.5 {
		t.Fatalf("reduced-motion settings tab content moved from %.1f to %.1f", immRow.X, settledRow.X)
	}
}

func isCobalt(p color.RGBA) bool {
	return p.B > 180 && int(p.B)-int(p.R) > 90
}

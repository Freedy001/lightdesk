package ui

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/search"
	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/theme"
)

func TestSystemPhotosContentSearchToolbar(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.SystemPhotos.Active = true
	browser.SetLibrary(server.Result{Photos: []server.Photo{{ID: "sample", AssetID: "sample/L0/001"}}})
	view := ui.NewTester(rootView(browser), 860, 580)
	field, ok := view.Find("描述照片")
	if !ok || field.W <= 0 || field.X < state.SidebarWidth || field.X+field.W > 860 {
		t.Fatalf("system Photos search field is missing or clipped: %+v", field)
	}
	view.Key(ui.Cmd, ui.KeyF)
	view.Type("雪山日出")
	if browser.Search.Draft != "雪山日出" {
		t.Fatalf("search shortcut did not focus system Photos input: %q", browser.Search.Draft)
	}
	view.Key(0, ui.KeyEnter)
	if !browser.Search.DetailsOpen {
		t.Fatal("submitting a search without a model should open model settings")
	}
	browser.Search.DetailsOpen = false
	browser.Search.Submitted, browser.Search.Phase = "雪山日出", state.SearchEmpty
	browser.Filtered = nil
	view.Frame()
	if !view.HasText("当前筛选下没有已建库照片") {
		t.Fatal("system Photos should display the content-search empty state")
	}
}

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
		for _, name := range []string{"描述照片", "切换外观", "紧凑正方形"} {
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

	// Verify removed legacy copy, close button, and bottom save/cancel footer are absent.
	for _, forbidden := range []string{
		"轻量快速", "均衡", "高精度", "召回模型档位", "模型存储位置", "更改目录…",
		"模型由应用统一托管，无需手动管理存储目录", "保存设置",
	} {
		if view.HasText(forbidden) {
			t.Fatalf("forbidden text %q found in settings modal", forbidden)
		}
	}
	if _, ok := view.Find("关闭弹窗"); ok {
		t.Fatal("header close button should be removed from settings modal")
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

	// Selecting the rerank download target must not automatically enable the 二次精排 switch.
	if err := view.Click("下载到二次精排"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.DownloadTarget != search.SlotRerank {
		t.Fatalf("download target = %q, want %q", browser.Search.DownloadTarget, search.SlotRerank)
	}
	if browser.Search.DraftConfig.RerankEnabled {
		t.Fatal("selecting rerank download target should not auto-enable 二次精排")
	}

	// Verify missing-projector warning and paired-projector status render clearly on local model plates.
	browser.Search.EmbedStatus = search.LocalModelStatus{
		Ready:     true,
		Filename:  "Qwen.Qwen3-VL-Embedding-2B.Q2_K.gguf",
		Projector: "mmproj-Qwen.Qwen3-VL-Embedding-2B.f16.gguf",
		SizeBytes: 1597192352,
	}
	browser.Search.RerankStatus = search.LocalModelStatus{
		Ready:     true,
		Filename:  "Qwen3-VL-Reranker-2B.IQ4_XS.gguf",
		SizeBytes: 1016282976,
	}
	view.Frame()
	if !view.HasText("已校验可用") || !view.HasText("视觉投影：mmproj-Qwen.Qwen3-VL-Embedding-2B.f16.gguf") {
		t.Fatalf("paired model plate missing ready status or projector name: %q", view.Texts())
	}
	if !view.HasText("缺少视觉投影") || !view.HasText("未配对 mmproj，多模态看图/精排将不可用") {
		t.Fatalf("missing-projector model plate did not surface warning copy: %q", view.Texts())
	}
	browser.Search.RerankStatus = search.LocalModelStatus{
		Ready:                 true,
		Filename:              "Qwen3-VL-Reranker-2B.IQ4_XS.gguf",
		Projector:             "Qwen3-VL-Reranker-2B.mmproj-f16.gguf",
		SizeBytes:             1835678208,
		MissingRerankTemplate: true,
	}
	view.Frame()
	if !view.HasText("缺少精排模板") || !view.HasText("GGUF 缺少精排模板，请换用兼容仓库") {
		t.Fatalf("incompatible reranker plate did not surface template warning copy: %q", view.Texts())
	}
	browser.Search.EmbedStatus = search.LocalModelStatus{}
	browser.Search.RerankStatus = search.LocalModelStatus{}
	view.Frame()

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
	// Pressing Enter applies remote settings immediately without a Save button, keeping the dialog open until dismissed.
	view.Key(0, ui.KeyEnter)
	if !browser.Search.HasModel() || browser.Search.Config.Mode != search.ModeRemote {
		t.Fatalf("remote backend did not activate immediately from settings modal: err=%q", browser.Search.ModelErr)
	}
	if remote := browser.Search.Config.Remote; remote.BaseURL != baseURL || remote.EmbedModel != embedModel {
		t.Fatalf("manual remote settings were not applied: URL=%q model=%q", remote.BaseURL, remote.EmbedModel)
	}
	if !browser.Search.DetailsOpen {
		t.Fatal("settings modal should stay open after instant apply until dismissed")
	}
	view.Key(0, ui.KeyEscape)
	if browser.Search.DetailsOpen {
		t.Fatal("Esc did not dismiss settings modal")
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

	// The indexing job emits a completion event when its last batch is committed.
	browser.Task = ""
	browser.Search.Indexing = false
	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 100, Total: 100}
	browser.Search.IndexCompletedSeq++
	view.Frame()

	if err := view.Click("查看索引详情"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("已完成 100%") || !view.HasText("模型下载") {
		t.Fatalf("completion should appear alongside the active download: %q", view.Texts())
	}
	browser.Search.Downloads[search.SlotEmbed] = state.DownloadState{Stage: "done"}
	view.Frame()
	view.Advance(2999 * time.Millisecond)
	if _, ok := view.Find("查看索引详情"); !ok || !view.HasText("已完成 100%") {
		t.Fatal("index completion disappeared before three seconds")
	}
	view.Advance(time.Millisecond)
	if _, ok := view.Find("查看索引详情"); ok || browser.Search.IndexPopoverOpen {
		t.Fatal("completion indicator and popover should disappear after three seconds")
	}

	cached := state.New(t.Context(), server.New(t.TempDir()))
	cached.Search.Index = browser.Search.Index
	reopened := ui.NewTester(rootView(cached), 1100, 700)
	if _, ok := reopened.Find("查看索引详情"); ok {
		t.Fatal("reading an already completed index should not show a completion indicator")
	}

	browser.OpenSearchSettings()
	spec := search.LocalModelSpec{Filename: "embed.gguf", Projector: "mmproj-embed.gguf"}
	browser.Search.Config.Mode = search.ModeLocal
	browser.Search.Config.Embed = spec
	browser.Search.EmbedStatus = search.LocalModelStatus{Ready: true, Filename: spec.Filename, Projector: spec.Projector}
	view.SetSize(860, 580)
	if !view.HasText("已完成 100%") || !view.HasText("已索引 100 / 100 张 · 可按画面搜索") {
		t.Fatalf("settings lost the completion details: %q", view.Texts())
	}
	plate, _ := view.Find("召回模型上传区")
	details, ok := view.Find("照片索引详情")
	projector, _ := view.Find("视觉投影：mmproj-embed.gguf")
	replace, _ := view.Find("更换召回模型")
	if !ok || details.X < plate.X || details.X+details.W > plate.X+plate.W ||
		details.Y <= projector.Y+projector.H || details.Y+details.H > replace.Y {
		t.Fatalf("index details should fit below the recall projector and above the actions: plate=%+v projector=%+v details=%+v actions=%+v", plate, projector, details, replace)
	}

	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 100, Total: 110}
	browser.Search.Indexing = true
	view.Frame()
	if !view.HasText("建库中 90%") || !view.HasText("已索引 100 / 110") {
		t.Fatalf("settings should update as indexing proceeds: %q", view.Texts())
	}
}

func TestMemoryPressureRingPopoverAndToolbarChip(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.SetLibrary(server.Result{Root: t.TempDir()})
	view := ui.NewTester(rootView(browser), 1200, 720)

	// Active indexing shows both bottom-left ring and top toolbar inline index chip.
	browser.Search.Indexing = true
	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 40, Total: 100}
	view.Frame()

	if _, ok := view.Find("查看索引详情"); !ok {
		t.Fatal("missing bottom-left ring during active indexing")
	}
	if _, ok := view.Find("查看内容索引状态"); !ok || !view.HasText("索引 40/100") {
		t.Fatalf("missing toolbar indexing chip: texts=%q", view.Texts())
	}

	// Clicking the toolbar chip opens the anchored details popover; clicking again dismisses it cleanly.
	if err := view.Click("查看内容索引状态"); err != nil {
		t.Fatal(err)
	}
	if !browser.Search.IndexPopoverOpen || !view.HasText("模型向量建库") {
		t.Fatalf("toolbar index chip did not open details popover: open=%v texts=%q", browser.Search.IndexPopoverOpen, view.Texts())
	}

	// macOS memory warning pauses indexing WITHOUT hiding the ring or forcing the popover closed.
	browser.Search.Indexing = false
	browser.Search.Pressure = platform.MemoryWarning
	view.Frame()

	if _, ok := view.Find("查看索引详情"); !ok {
		t.Fatal("bottom-left ring vanished during macOS memory pressure pause")
	}
	if !browser.Search.IndexPopoverOpen {
		t.Fatal("open index popover should stay open during memory pressure pause")
	}
	if !view.HasText("内存紧张暂停 40%") || !view.HasText("已索引 40 / 100") || !view.HasText("强制继续") || !view.HasText("内存暂停 40/100") {
		t.Fatalf("memory pressure pause copy missing from popover or toolbar: texts=%q", view.Texts())
	}

	browser.Search.Pressure = platform.MemoryCritical
	view.Frame()
	if !view.HasText("内存严重不足 40%") {
		t.Fatalf("critical memory pressure should explain why indexing paused: texts=%q", view.Texts())
	}
	if err := view.Click("强制继续"); err != nil {
		t.Fatalf("critical memory pressure should offer a clickable 强制继续 action: %v", err)
	}
	browser.Search.Pressure = platform.MemoryWarning
	view.Frame()

	// Clicking the toolbar chip while popover is open dismisses the popover rather than immediately re-opening it.
	if err := view.Click("查看内容索引状态"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.IndexPopoverOpen {
		t.Fatal("clicking toolbar chip while popover is open should dismiss it")
	}

	// Compact minimum width (860 DIP) keeps toolbar chip and all header controls unclipped.
	view.SetSize(860, 640)
	for _, name := range []string{"描述照片", "查看内容索引状态", "切换外观", "紧凑正方形"} {
		rect, ok := view.Find(name)
		if !ok || rect.W <= 0 || rect.X < state.SidebarWidth || rect.X+rect.W > 860 {
			t.Fatalf("860 DIP: %q missing or clipped during memory pause: %+v", name, rect)
		}
	}
	if !view.HasText("内存暂停") {
		t.Fatalf("compact toolbar chip missing short memory pause label: texts=%q", view.Texts())
	}
	view.SetSize(1200, 720)

	// Completed with failed photos keeps indicator and retry action reachable.
	browser.Search.Pressure = platform.MemoryNormal
	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 95, Failed: 5, Total: 100}
	browser.Search.IndexPopoverOpen = true
	view.Frame()
	if !view.HasText("已完成（有失败）") || !view.HasText("重试失败") || !view.HasText("5 张失败") {
		t.Fatalf("partial failure state missing retry affordance: texts=%q", view.Texts())
	}

	// Error state surfaces IndexErr inside popover and toolbar chip.
	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 40, Total: 100}
	browser.Search.IndexErr = "推理服务连接失败"
	view.Frame()
	if !view.HasText("建库中断") || !view.HasText("推理服务连接失败") {
		t.Fatalf("index error state missing error details: texts=%q", view.Texts())
	}

	// Clean completion clears the toolbar chip and briefly shows the sidebar check even with reduced motion.
	view.SetPreferences(ui.Preferences{ReduceMotion: true})
	browser.Search.IndexErr = ""
	browser.Search.Index = search.IndexStatus{Enabled: true, Ready: 100, Total: 100}
	browser.Search.IndexCompletedSeq++
	view.Frame()
	if _, ok := view.Find("查看内容索引状态"); ok {
		t.Fatal("toolbar inline index chip should hide once indexing is cleanly complete")
	}
	if _, ok := view.Find("查看索引详情"); !ok || !view.HasText("已完成 100%") {
		t.Fatalf("completed indicator or popover summary missing: texts=%q", view.Texts())
	}
	view.Advance(3 * time.Second)
	if _, ok := view.Find("查看索引详情"); ok {
		t.Fatal("the completed indicator should expire with reduced motion enabled")
	}
}

func TestSettingsModalDismissFlushesPendingRemoteEdits(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.SetLibrary(server.Result{Root: t.TempDir()})
	view := ui.NewTester(rootView(browser), 960, 720)
	browser.OpenSearchSettings()
	view.Frame()

	if _, ok := view.Find("关闭弹窗"); ok {
		t.Fatal("header close button should not exist in settings modal")
	}
	if _, ok := view.Find("保存设置"); ok {
		t.Fatal("save button should not exist in settings modal")
	}

	if err := view.Click("外部服务"); err != nil {
		t.Fatal(err)
	}
	input, ok := view.AccessByRole(ui.RoleTextField, "召回模型名")
	if !ok {
		t.Fatal("missing remote embed model field")
	}
	r := input.Bounds
	view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("dismiss-applied-model")
	// Dismissing via Esc should close the modal and flush the pending remote edit immediately.
	view.Key(0, ui.KeyEscape)
	if browser.Search.DetailsOpen {
		t.Fatal("Esc did not dismiss settings modal")
	}
	if !browser.Search.HasModel() || browser.Search.Config.Mode != search.ModeRemote || browser.Search.Config.Remote.EmbedModel != "dismiss-applied-model" {
		t.Fatalf("dismissing settings modal did not apply pending remote edit: mode=%q model=%q err=%q",
			browser.Search.Config.Mode, browser.Search.Config.Remote.EmbedModel, browser.Search.ModelErr)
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

	// Tabs should be stacked vertically in the left sidebar, to the left of the detail pane.
	if math.Abs(float64(localTab.X-envTab.X)) > 1 || !(localTab.Y+localTab.H < envTab.Y) {
		t.Fatalf("settings tabs are not stacked vertically on the left: local=%+v env=%+v", localTab, envTab)
	}
	contentRect, ok := view.Find("召回模型")
	if !ok || contentRect.X <= localTab.X+localTab.W {
		t.Fatalf("settings detail content is not placed to the right of sidebar tabs: local=%+v content=%+v", localTab, contentRect)
	}

	// Scan the right side of the sidebar tabs for the cobalt active selection pill
	// (avoiding the left icon badge column so inactive blue badges don't skew the centroid).
	pillCenterY := func() float64 {
		t.Helper()
		img := view.Image()
		x0 := int(localTab.X + localTab.W - 28)
		x1 := int(localTab.X + localTab.W - 6)
		y0 := int(localTab.Y) - 4
		y1 := int(envTab.Y+envTab.H) + 4
		var sum, count float64
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				p := img.RGBAAt(x, y)
				if isCobalt(p) {
					sum += float64(y)
					count++
				}
			}
		}
		if count == 0 {
			t.Fatalf("cobalt settings sidebar pill not found in x=%d..%d y=%d..%d (local=%+v env=%+v)",
				x0, x1, y0, y1, localTab, envTab)
		}
		return sum / count
	}

	startY := pillCenterY()

	// Switch downward: 本地模型 (0) -> 环境 (4).
	if err := view.Click("环境"); err != nil {
		t.Fatal(err)
	}
	view.Advance(45 * time.Millisecond)
	midY := pillCenterY()
	envRowMid, ok := view.Find("ExifTool 元数据引擎")
	if !ok {
		t.Fatal("missing environment tab content mid-transition")
	}
	view.Advance(380 * time.Millisecond)
	endY := pillCenterY()
	envRowEnd, ok := view.Find("ExifTool 元数据引擎")
	if !ok {
		t.Fatal("missing environment tab content after settle")
	}

	if !(startY < midY && midY < endY) {
		t.Fatalf("settings sidebar pill did not slide downward: start=%.1f mid=%.1f end=%.1f", startY, midY, endY)
	}
	if !(envRowMid.Y > envRowEnd.Y+2) {
		t.Fatalf("environment tab content did not slide in from below: midY=%.1f settledY=%.1f", envRowMid.Y, envRowEnd.Y)
	}

	// Switch upward: 环境 (4) -> 外部服务 (1).
	if err := view.Click("外部服务"); err != nil {
		t.Fatal(err)
	}
	view.Advance(45 * time.Millisecond)
	backMidY := pillCenterY()
	remoteMid, ok := view.Find("测试连接")
	if !ok {
		t.Fatal("missing remote tab content mid-transition")
	}
	view.Advance(380 * time.Millisecond)
	backEndY := pillCenterY()
	remoteEnd, ok := view.Find("测试连接")
	if !ok {
		t.Fatal("missing remote tab content after settle")
	}

	if !(endY > backMidY && backMidY > backEndY) {
		t.Fatalf("settings sidebar pill did not slide upward: start=%.1f mid=%.1f end=%.1f", endY, backMidY, backEndY)
	}
	if !(remoteMid.Y < remoteEnd.Y-2) {
		t.Fatalf("remote tab content did not slide in from above: midY=%.1f settledY=%.1f", remoteMid.Y, remoteEnd.Y)
	}

	// Vertical keyboard arrow navigation works via TabsBase.
	view.Key(0, ui.KeyUp)
	if browser.Search.DialogTab != state.SearchTabLocal {
		t.Fatalf("up arrow did not move back to 本地模型 tab: got %d", browser.Search.DialogTab)
	}
	view.Advance(380 * time.Millisecond)

	// ReduceMotion settles immediately without vertical slide.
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
	if math.Abs(float64(immRow.Y-settledRow.Y)) > 0.5 {
		t.Fatalf("reduced-motion settings tab content moved from %.1f to %.1f", immRow.Y, settledRow.Y)
	}
}

func isCobalt(p color.RGBA) bool {
	return p.B > 180 && int(p.B)-int(p.R) > 90
}

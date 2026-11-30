package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/server"
	"lightdesk/internal/ui/state"
)

func TestContentSearchToolbar(t *testing.T) {
	browser := state.New(t.Context(), server.New(t.TempDir()))
	browser.SetLibrary(server.Result{Root: t.TempDir()})
	view := ui.NewTester(rootView(browser), 860, 580)
	if err := view.Click("按内容"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.Mode != state.ContentSearch || !view.HasText("需要模型包") {
		t.Fatal("content mode did not show model setup")
	}
	for _, width := range []int{860, 1400} {
		view.SetSize(width, 580)
		for _, name := range []string{"按文件名", "按内容", "描述照片", "搜索", "导入模型包", "索引详情"} {
			rect, ok := view.Find(name)
			if !ok || rect.W <= 0 || rect.X < state.SidebarWidth || rect.X+rect.W > float32(width) {
				t.Fatalf("%d DIP: %q missing or clipped: %+v", width, name, rect)
			}
		}
	}

	view.Key(ui.Cmd, ui.KeyF)
	view.Type("手里拿着咖啡杯")
	if browser.Search.Draft != "手里拿着咖啡杯" || browser.Query != "" {
		t.Fatal("search shortcut did not focus the description")
	}
	if err := view.Click("索引详情"); err != nil {
		t.Fatal(err)
	}
	if !browser.Search.DetailsOpen || !view.HasText("照片索引与模型") {
		t.Fatal("index details did not open")
	}
	view.Key(0, ui.KeyEscape)
	if err := view.Click("按文件名"); err != nil {
		t.Fatal(err)
	}
	if browser.Search.Mode != state.FilenameSearch {
		t.Fatal("filename mode was not restored")
	}
}

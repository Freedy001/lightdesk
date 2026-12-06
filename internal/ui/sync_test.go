package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"lightdesk/internal/library"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/ui/state"
	"lightdesk/internal/ui/usersettings"
)

func TestAppInjectsDefaultSyncProvider(t *testing.T) {
	a := newBrowser(t.Context(), library.New(t.TempDir()))
	cfg := a.Sync.Config
	cfg.OAuthClientID, cfg.OAuthClientSecret = "desktop-client", "desktop-secret"
	provider := a.Sync.ProviderFactory(cfg, filepath.Join(t.TempDir(), "gdrive-token.json"))
	if provider == nil || provider.Name() != "gdrive" {
		t.Fatalf("unexpected default sync provider %T", provider)
	}
	credentials, ok := provider.(ldsync.OAuthCredentialProvider)
	if !ok {
		t.Fatal("default provider does not expose OAuth credentials")
	}
	if id, secret := credentials.ResolveCredentials(cfg.OAuthClientID, cfg.OAuthClientSecret); id != cfg.OAuthClientID || secret != cfg.OAuthClientSecret {
		t.Fatal("default provider did not resolve configured credentials")
	}
	if metadata, ok := provider.(ldsync.ProviderMetadata); !ok || metadata.DefaultRootFolderName() != "Lightdesk Photos" {
		t.Fatal("default provider does not expose the app folder name")
	}
}

func TestSyncMultiPairDrivenByOpenedAlbums(t *testing.T) {
	ctx := context.Background()
	b := state.New(ctx, library.New(t.TempDir()))
	dataDir := t.TempDir()
	if err := b.LoadUserData(dataDir); err != nil {
		t.Fatalf("LoadUserData: %v", err)
	}

	dirA := filepath.Join(t.TempDir(), "A7C-Archive")
	dirB := filepath.Join(t.TempDir(), "2026-Travel")
	b.Root = dirA
	b.History = usersettings.SourceHistory{Paths: []string{dirA, dirB}}

	avail := b.AvailableSyncLocalDirs()
	if len(avail) != 2 || avail[0] != dirA || avail[1] != dirB {
		t.Fatalf("unexpected AvailableSyncLocalDirs: %v", avail)
	}

	b.BeginAddSyncPair()
	if b.Sync.AddPairLocal != dirA || b.Sync.AddPairRemote != "A7C-Archive" {
		t.Fatalf("unexpected AddPair defaults: local=%q remote=%q", b.Sync.AddPairLocal, b.Sync.AddPairRemote)
	}
	b.ConfirmAddSyncPair()
	if len(b.Sync.Config.Pairs) != 1 {
		t.Fatalf("expected 1 pair, got %d", len(b.Sync.Config.Pairs))
	}

	// Second pair should default to remaining unbound opened album dirB.
	b.BeginAddSyncPair()
	if b.Sync.AddPairLocal != dirB || b.Sync.AddPairRemote != "2026-Travel" {
		t.Fatalf("expected second AddPair default dirB, got local=%q remote=%q", b.Sync.AddPairLocal, b.Sync.AddPairRemote)
	}
	b.Sync.AddPairMode = ldsync.ModeUploadOnly
	b.ConfirmAddSyncPair()
	if len(b.Sync.Config.Pairs) != 2 {
		t.Fatalf("expected 2 pairs, got %d", len(b.Sync.Config.Pairs))
	}
	if b.Sync.Config.Pairs[1].Mode != ldsync.ModeUploadOnly {
		t.Fatalf("expected second pair mode upload_only, got %v", b.Sync.Config.Pairs[1].Mode)
	}

	// Duplicate local binding must be rejected.
	b.BeginAddSyncPair()
	b.Sync.AddPairLocal = dirA
	b.ConfirmAddSyncPair()
	if b.Sync.AddPairErr == "" || len(b.Sync.Config.Pairs) != 2 {
		t.Fatalf("expected duplicate pair rejection, err=%q count=%d", b.Sync.AddPairErr, len(b.Sync.Config.Pairs))
	}

	// Mode change & removal.
	pairID := b.Sync.Config.Pairs[0].ID
	b.SetSyncPairMode(pairID, ldsync.ModePullOnly)
	if b.Sync.Config.Pairs[0].Mode != ldsync.ModePullOnly {
		t.Fatalf("expected ModePullOnly, got %v", b.Sync.Config.Pairs[0].Mode)
	}
	b.RemoveSyncPair(pairID)
	if len(b.Sync.Config.Pairs) != 1 {
		t.Fatalf("expected 1 pair after removal, got %d", len(b.Sync.Config.Pairs))
	}
}

func TestSyncSettingsShowsRegisteredDevices(t *testing.T) {
	a := state.New(t.Context(), library.New(t.TempDir()))
	a.Sync.Config.Account = ldsync.AccountInfo{Email: "studio@example.com", Connected: true}
	at := time.Date(2026, 12, 3, 14, 20, 0, 0, time.Local)
	a.Sync.Devices = []ldsync.DeviceRecord{
		{Key: ldsync.DeviceKey(a.Sync.Config.DeviceID), Name: "This Mac", RegisteredAt: at},
		{Key: "remote", Name: "Studio Mac", RegisteredAt: at, LastSyncAt: at.Add(time.Hour)},
	}
	a.Sync.DeviceError = "无法刷新同步设备：网络不可用"
	a.OpenSyncSettings()
	view := ui.NewTester(rootView(a), 1180, 860)
	for _, label := range []string{
		"同步设备", "刷新设备", "This Mac", "本机", "登记时间 2026-12-03 14:20", "尚未同步",
		"Studio Mac", "最近成功同步 2026-12-03 15:20", "无法刷新同步设备：网络不可用",
	} {
		if !view.HasText(label) {
			t.Fatalf("device list missing %q, texts=%q", label, view.Texts())
		}
	}
}

func TestPhotoSyncBadgeStrictVisibility(t *testing.T) {
	ctx := context.Background()
	b := state.New(ctx, library.New(t.TempDir()))
	root := t.TempDir()
	b.Sync.Config.Account = ldsync.AccountInfo{Email: "user@example.com", Connected: true}
	b.Sync.Config.UpsertPair(ldsync.SyncPair{LocalRoot: root, RemoteRootName: "Archive", Mode: ldsync.ModeMirror, Enabled: true})

	syncedPath := filepath.Join(root, "synced.JPG")
	unsyncedPath := filepath.Join(root, "unsynced.JPG")
	uploadingPath := filepath.Join(root, "uploading.ARW")
	downloadingPath := filepath.Join(root, "downloading.JPG")
	conflictPath := filepath.Join(root, "conflict.JPG")

	b.Sync.Snapshot = ldsync.EngineSnapshot{
		Phase: ldsync.PhaseConflict,
		FileStates: map[string]ldsync.FileSyncState{
			syncedPath:      ldsync.FileStateSynced,
			unsyncedPath:    ldsync.FileStateUnsynced,
			uploadingPath:   ldsync.FileStateUploading,
			downloadingPath: ldsync.FileStateDownloading,
			conflictPath:    ldsync.FileStateConflict,
		},
		Conflicts: []ldsync.ConflictItem{{ID: "c1", LocalRoot: root, RelPath: "conflict.JPG"}},
	}

	if _, _, show := b.PhotoSyncBadge(library.Photo{Path: syncedPath}); show {
		t.Fatal("synced photo must NOT show a badge on cover")
	}
	if _, _, show := b.PhotoSyncBadge(library.Photo{Path: conflictPath}); show {
		t.Fatal("conflicted photo must NOT show a conflict badge on cover")
	}
	if label, transferring, show := b.PhotoSyncBadge(library.Photo{Path: unsyncedPath}); !show || transferring || label != "未同步" {
		t.Fatalf("unexpected unsynced badge: label=%q transferring=%v show=%v", label, transferring, show)
	}
	if label, transferring, show := b.PhotoSyncBadge(library.Photo{Path: uploadingPath}); !show || !transferring || label != "上传中" {
		t.Fatalf("unexpected uploading badge: label=%q transferring=%v show=%v", label, transferring, show)
	}
	if label, transferring, show := b.PhotoSyncBadge(library.Photo{Path: downloadingPath}); !show || !transferring || label != "下载中" {
		t.Fatalf("unexpected downloading badge: label=%q transferring=%v show=%v", label, transferring, show)
	}
}

func TestConflictDialogSeparatedFromSettings(t *testing.T) {
	ctx := context.Background()
	b := state.New(ctx, library.New(t.TempDir()))

	b.OpenSyncSettings()
	if !b.Settings.Open || b.Settings.Tab != state.SettingsTabSync || b.Sync.ConflictDialogOpen {
		t.Fatalf("OpenSyncSettings state mismatch: settings=%v tab=%d conflict=%v",
			b.Settings.Open, b.Settings.Tab, b.Sync.ConflictDialogOpen)
	}

	b.OpenSyncConflictDialog()
	if !b.Sync.ConflictDialogOpen || b.Settings.Open || b.Search.IndexPopoverOpen {
		t.Fatalf("OpenSyncConflictDialog should open standalone conflict modal and close Settings/Popover")
	}

	b.DismissSyncConflictDialog()
	if b.Sync.ConflictDialogOpen {
		t.Fatal("DismissSyncConflictDialog should close dialog")
	}
}

func TestSidebarShowsOnlyManualSyncProgress(t *testing.T) {
	a := state.New(t.Context(), library.New(t.TempDir()))
	a.Sync.Config.Account = ldsync.AccountInfo{Email: "studio@example.com", Connected: true}
	a.Sync.Config.UpsertPair(ldsync.SyncPair{LocalRoot: t.TempDir(), RemoteRootName: "Archive", Enabled: true})
	a.Sync.Snapshot.Phase = ldsync.PhaseIdle
	view := ui.NewTester(rootView(a), 1180, 760)
	if _, ok := view.Find("查看索引详情"); ok {
		t.Fatal("idle sync should hide the indicator")
	}

	a.Sync.Snapshot = ldsync.EngineSnapshot{
		Phase:            ldsync.PhaseSyncing,
		CurrentDirection: ldsync.DirectionUpload,
		CurrentFile:      "DSC01228.jpg",
		DoneFiles:        37,
		TotalFiles:       1243,
		SpeedBPS:         12_800_000,
	}
	view.Frame()
	if _, ok := view.Find("查看索引详情"); ok {
		t.Fatal("automatic sync should hide the indicator")
	}

	a.Sync.Snapshot.ManualSync = ldsync.ManualSyncPending
	view.Frame()
	if err := view.Click("查看索引详情"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("准备同步") || view.HasText("上传中 · 37 / 1243 项 · 12.8 MB/s") {
		t.Fatalf("pending manual sync should show preparation while background work finishes, texts=%q", view.Texts())
	}

	a.Sync.Snapshot.ManualSync = ldsync.ManualSyncRunning
	view.Frame()
	if _, ok := view.Find("上传中 · 37 / 1243 项 · 12.8 MB/s"); !ok {
		t.Fatalf("expected transfer progress and speed without the filename, texts=%q", view.Texts())
	}
	a.Sync.Snapshot.SpeedBPS = 25_000
	view.Frame()
	if _, ok := view.Find("上传中 · 37 / 1243 项 · 25.0 KB/s"); !ok {
		t.Fatalf("expected low transfer speed in KB/s, texts=%q", view.Texts())
	}
	a.Sync.Snapshot = ldsync.EngineSnapshot{Phase: ldsync.PhaseIdle, LastSyncAt: time.Now()}
	view.Frame()
	if _, ok := view.Find("查看索引详情"); ok || a.Search.IndexPopoverOpen {
		t.Fatal("finished manual sync should hide the indicator and dismiss the popover")
	}
}

func TestSyncConflictModalOpensFromSettings(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := state.New(ctx, library.New(t.TempDir()))
	a.Update = func(func()) {}

	root := t.TempDir()
	syncedPath := filepath.Join(root, "synced.JPG")
	unsyncedPath := filepath.Join(root, "unsynced.JPG")
	uploadingPath := filepath.Join(root, "uploading.ARW")
	conflictPath := filepath.Join(root, "conflict.JPG")

	a.SetLibrary(library.Result{
		Root: root,
		Photos: []library.Photo{
			{ID: "p1", Name: "synced.JPG", Path: syncedPath, Kind: "JPEG", Taken: "2026-12-02 10:00:00", Date: "2026-12-02"},
			{ID: "p2", Name: "unsynced.JPG", Path: unsyncedPath, Kind: "JPEG", Taken: "2026-12-02 10:01:00", Date: "2026-12-02"},
			{ID: "p3", Name: "uploading.ARW", Path: uploadingPath, Kind: "RAW", Taken: "2026-12-02 10:02:00", Date: "2026-12-02"},
			{ID: "p4", Name: "conflict.JPG", Path: conflictPath, Kind: "JPEG", Taken: "2026-12-02 10:03:00", Date: "2026-12-02"},
		},
	})

	a.Sync.Config.Account = ldsync.AccountInfo{
		Email:       "studio@example.com",
		DisplayName: "Studio",
		Connected:   true,
		QuotaLimit:  100 << 30,
		QuotaUsed:   34 << 30,
	}
	a.Sync.Config.UpsertPair(ldsync.SyncPair{
		LocalRoot:      root,
		RemoteRootName: "A7C-Archive",
		Mode:           ldsync.ModeMirror,
		Enabled:        true,
	})
	a.Sync.Snapshot = ldsync.EngineSnapshot{
		Phase: ldsync.PhaseConflict,
		FileStates: map[string]ldsync.FileSyncState{
			syncedPath:    ldsync.FileStateSynced,
			unsyncedPath:  ldsync.FileStateUnsynced,
			uploadingPath: ldsync.FileStateUploading,
			conflictPath:  ldsync.FileStateConflict,
		},
		Conflicts: []ldsync.ConflictItem{{
			ID:           "c1",
			PairID:       a.Sync.Config.Pairs[0].ID,
			LocalRoot:    root,
			RelPath:      "conflict.JPG",
			DriveFileID:  "drv-99",
			LocalSize:    6 << 20,
			LocalMtime:   time.Now().UnixNano(),
			LocalMD5:     "aaaabbbb11112222",
			RemoteSize:   6200000,
			RemoteMtime:  time.Now().UnixNano(),
			RemoteMD5:    "ccccdddd33334444",
			RemoteDevice: "MacBook Air",
		}},
	}

	view := ui.NewTester(rootView(a), 1180, 760)

	// 1. Gallery covers show ONLY 未同步 and 上传中 — NEVER 已同步 or 冲突 banner!
	if !view.HasText("未同步") || !view.HasText("上传中") {
		t.Fatalf("expected gallery covers to show 未同步 and 上传中, texts=%q", view.Texts())
	}
	if view.HasText("已同步") {
		t.Fatalf("gallery covers must never show 已同步, texts=%q", view.Texts())
	}

	if _, ok := view.Find("查看索引详情"); ok {
		t.Fatal("sync conflict should not leave a ring in the sidebar")
	}

	a.OpenSyncSettings()
	view.Frame()
	if !a.Settings.Open || a.Sync.ConflictDialogOpen {
		t.Fatalf("expected Settings.Open=true and ConflictDialogOpen=false")
	}
	if !view.HasText("云盘同步") || !view.HasText("本机与云端目录映射") || !view.HasText("删除保护（安全模式）") {
		t.Fatalf("settings sync tab missing expected sections: texts=%q", view.Texts())
	}
	if view.HasText("使用云端覆盖本机") {
		t.Fatalf("settings sync tab must NOT mix in conflict resolution cards")
	}

	// Hovering the OAuth help button opens the setup guide.
	helpRect, ok := view.Find("查看 OAuth 凭据配置说明")
	if !ok || helpRect.W <= 0 {
		t.Fatalf("missing OAuth help '?' button in sync settings tab: %+v", helpRect)
	}
	view.Move(helpRect.X+helpRect.W/2, helpRect.Y+helpRect.H/2)
	view.Frame()
	if !view.HasText("如何获取 Google OAuth 客户端凭据（免费）") || !view.HasText("桌面应用") {
		t.Fatalf("hovering '?' did not render OAuth setup guide overlay: texts=%q", view.Texts())
	}

	if err := view.Click("前往处理冲突"); err != nil {
		t.Fatalf("click 前往处理冲突: %v", err)
	}
	if !a.Sync.ConflictDialogOpen || a.Settings.Open {
		t.Fatalf("expected ConflictDialogOpen=true and Settings.Open=false, got conflict=%v settings=%v",
			a.Sync.ConflictDialogOpen, a.Settings.Open)
	}
	if !view.HasText("同步冲突") || !view.HasText("保留双方") || !view.HasText("conflict.JPG") {
		t.Fatalf("sync conflict dialog missing expected content: texts=%q", view.Texts())
	}
}

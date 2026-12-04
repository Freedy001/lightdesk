package sync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type failingDeviceSyncProvider struct {
	*mockProvider
	upload func() error
}

func (p *failingDeviceSyncProvider) UploadFile(ctx context.Context, request UploadRequest) (RemoteItem, error) {
	if p.upload != nil {
		if err := p.upload(); err != nil {
			return RemoteItem{}, err
		}
	}
	return p.mockProvider.UploadFile(ctx, request)
}

func TestDeviceProgressFromSyncPass(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db := filepath.Join(t.TempDir(), "sync.sqlite3")
	store, err := OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	provider := &failingDeviceSyncProvider{mockProvider: newMockProvider()}
	root, _ := provider.EnsureAppRoot(ctx)
	folder, _ := provider.EnsurePairFolder(ctx, root.ID, "Album")
	cfg := DefaultConfig()
	cfg.Pairs = []SyncPair{{ID: "pair", LocalRoot: dir, RemoteRootID: folder.ID, Enabled: true, Mode: ModeMirror}}
	events := 0
	const account = "photo@example.com"
	createEngine := func() *Engine {
		return NewEngine(EngineOptions{
			Store: store, Config: cfg, Provider: provider,
			OnDeviceSync: func(accountID, deviceID string) {
				if accountID != account || deviceID != cfg.DeviceID {
					t.Errorf("unexpected completion identity: %s, %s", accountID, deviceID)
				}
				events++
			},
		})
	}
	progress := func() DeviceProgress {
		t.Helper()
		value, err := store.DeviceProgress(ctx, account, cfg.DeviceID)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	engine := createEngine()
	if err := engine.RunOnce(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if progress() != (DeviceProgress{}) || events != 0 {
		t.Fatal("unverified startup wrote device progress")
	}
	engine.SetDeviceAccount(account)
	first := progress()
	if first.FirstSyncAt.IsZero() || !first.LastChangedAt.IsZero() || events != 1 {
		t.Fatalf("initial empty pass = %+v, events=%d", first, events)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	engine = createEngine()
	engine.SetDeviceAccount(account)
	if err := engine.RunOnce(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if got := progress(); got != first || events != 1 {
		t.Fatalf("empty pass after restart = %+v, events=%d", got, events)
	}

	localFile := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(localFile, []byte("local photo"), 0600); err != nil {
		t.Fatal(err)
	}
	errUpload := errors.New("offline")
	provider.upload = func() error { return errUpload }
	if err := engine.RunOnce(ctx, ""); !errors.Is(err, errUpload) {
		t.Fatalf("failing pass returned %v", err)
	}
	engine.Pause()
	if err := engine.RunOnce(ctx, ""); err != nil {
		t.Fatal(err)
	}
	engine.Resume()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := engine.RunOnce(canceled, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled pass returned %v", err)
	}
	if got := progress(); got != first || events != 1 {
		t.Fatalf("failure, pause or cancel advanced progress to %+v, events=%d", got, events)
	}

	provider.putRemote(folder.ID, "photo.jpg", "other-device", []byte("different photo"), time.Now())
	provider.upload = nil
	if err := engine.RunOnce(ctx, ""); err != nil {
		t.Fatal(err)
	}
	conflicts := engine.Snapshot().Conflicts
	if len(conflicts) != 1 || progress() != first || events != 1 {
		t.Fatalf("conflicted pass advanced progress or missed conflict: %+v, %d events", conflicts, events)
	}
	if err := engine.ResolveConflict(ctx, conflicts[0].ID, ResolveUseLocal); err != nil {
		t.Fatal(err)
	}
	changed := progress()
	if changed.LastChangedAt.IsZero() || changed.FirstSyncAt != first.FirstSyncAt || events != 2 {
		t.Fatalf("resolved pass = %+v, events=%d", changed, events)
	}

	unrelated, err := store.DeviceProgress(ctx, "other@example.com", cfg.DeviceID)
	if err != nil || unrelated != (DeviceProgress{}) {
		t.Fatalf("other account = %+v, %v", unrelated, err)
	}
}

func TestDeviceProgressFromPullOnlyPass(t *testing.T) {
	ctx := t.Context()
	store, err := OpenStore(filepath.Join(t.TempDir(), "sync.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	provider := newMockProvider()
	root, _ := provider.EnsureAppRoot(ctx)
	folder, _ := provider.EnsurePairFolder(ctx, root.ID, "Shared")
	provider.putRemote(folder.ID, "remote.jpg", "other-device", []byte("cloud photo"), time.Now())
	cfg := DefaultConfig()
	dir := t.TempDir()
	cfg.Pairs = []SyncPair{{ID: "pull", LocalRoot: dir, RemoteRootID: folder.ID, Enabled: true, Mode: ModePullOnly}}
	engine := NewEngine(EngineOptions{Store: store, Provider: provider, Config: cfg, OnDeviceSync: func(_, _ string) {}})
	engine.SetDeviceAccount("photo@example.com")
	if err := engine.RunOnce(ctx, ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "remote.jpg"))
	if err != nil || string(data) != "cloud photo" {
		t.Fatalf("pull-only data = %q, %v", data, err)
	}
	value, err := store.DeviceProgress(ctx, "photo@example.com", cfg.DeviceID)
	if err != nil || value.FirstSyncAt.IsZero() || value.LastChangedAt.IsZero() {
		t.Fatalf("pull-only completion = %+v, %v", value, err)
	}
}

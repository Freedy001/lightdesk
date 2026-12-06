package sync

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type memRemoteFile struct {
	item RemoteItem
	data []byte
}

type mockProvider struct {
	mu            sync.Mutex
	authenticated bool
	nextID        int
	changeSeq     int
	files         map[string]*memRemoteFile // id -> file
	appRootID     string
	pairRoots     map[string]string // name -> id
	trashed       []string
}

func newMockProvider() *mockProvider {
	return &mockProvider{
		authenticated: true,
		files:         make(map[string]*memRemoteFile),
		pairRoots:     make(map[string]string),
	}
}

func (m *mockProvider) md5Bytes(b []byte) string {
	s := md5.Sum(b)
	return hex.EncodeToString(s[:])
}

func (m *mockProvider) allocID() string {
	m.nextID++
	return fmt.Sprintf("drv-%d", m.nextID)
}

func (m *mockProvider) Name() string { return "mock-gdrive" }
func (m *mockProvider) IsAuthenticated() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.authenticated
}
func (m *mockProvider) Authenticate(ctx context.Context) (AccountInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.authenticated = true
	return AccountInfo{Email: "photo@example.com", DisplayName: "Lightdesk", Connected: true}, nil
}
func (m *mockProvider) SignOut(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.authenticated = false
	return nil
}
func (m *mockProvider) GetAccountInfo(ctx context.Context) (AccountInfo, error) {
	return AccountInfo{Email: "photo@example.com", DisplayName: "Lightdesk", Connected: m.IsAuthenticated(), QuotaLimit: 100 << 30, QuotaUsed: 20 << 30}, nil
}
func (m *mockProvider) TestConnection(ctx context.Context) error { return nil }

func (m *mockProvider) EnsureAppRoot(ctx context.Context) (RemoteFolder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.appRootID == "" {
		m.appRootID = m.allocID()
	}
	return RemoteFolder{ID: m.appRootID, Name: "Lightdesk Photos", FullPath: "Lightdesk Photos"}, nil
}

func (m *mockProvider) ListPairFolders(ctx context.Context, appRootID string) ([]RemoteFolder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RemoteFolder
	for name, id := range m.pairRoots {
		out = append(out, RemoteFolder{ID: id, Name: name, FullPath: "Lightdesk Photos / " + name})
	}
	return out, nil
}

func (m *mockProvider) EnsurePairFolder(ctx context.Context, appRootID, name string) (RemoteFolder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.pairRoots[name]; ok {
		return RemoteFolder{ID: id, Name: name, FullPath: "Lightdesk Photos / " + name}, nil
	}
	id := m.allocID()
	m.pairRoots[name] = id
	return RemoteFolder{ID: id, Name: name, FullPath: "Lightdesk Photos / " + name}, nil
}

func (m *mockProvider) ListTree(ctx context.Context, rootID string) ([]RemoteItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RemoteItem
	// Collect items whose ancestor is rootID.
	byID := m.files
	resolveRel := func(f *memRemoteFile) (string, bool) {
		var parts []string
		cur := f
		for i := 0; i < 64; i++ {
			if cur.item.Trashed {
				return "", false
			}
			parts = append([]string{cur.item.Name}, parts...)
			if cur.item.ParentID == rootID {
				return NormalizeRelPath(path.Join(parts...)), true
			}
			parent, ok := byID[cur.item.ParentID]
			if !ok {
				return "", false
			}
			cur = parent
		}
		return "", false
	}
	for _, f := range byID {
		if rel, ok := resolveRel(f); ok {
			it := f.item
			it.RelPath = rel
			out = append(out, it)
		}
	}
	return out, nil
}

func (m *mockProvider) GetStartPageToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return fmt.Sprintf("tok-%d", m.changeSeq), nil
}

func (m *mockProvider) ListChanges(ctx context.Context, pageToken string) (ChangesPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	curTok := fmt.Sprintf("tok-%d", m.changeSeq)
	if pageToken == curTok {
		return ChangesPage{NextPageToken: curTok}, nil
	}
	return ChangesPage{
		Changes:       []RemoteChange{{FileID: "changed"}},
		NextPageToken: curTok,
	}, nil
}

func (m *mockProvider) EnsureFolder(ctx context.Context, parentID, name, originDevice, relHash string) (RemoteItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.files {
		if !f.item.Trashed && f.item.IsDir && f.item.ParentID == parentID && f.item.Name == name {
			return f.item, nil
		}
	}
	id := m.allocID()
	item := RemoteItem{
		ID:           id,
		ParentID:     parentID,
		Name:         name,
		IsDir:        true,
		ModifiedTime: time.Now(),
		CreatedTime:  time.Now(),
		OriginDevice: originDevice,
	}
	m.files[id] = &memRemoteFile{item: item}
	m.changeSeq++
	return item, nil
}

func (m *mockProvider) UploadFile(ctx context.Context, req UploadRequest) (RemoteItem, error) {
	data, err := os.ReadFile(req.LocalPath)
	if err != nil {
		return RemoteItem{}, err
	}
	if req.OnProgress != nil {
		req.OnProgress(int64(len(data)), int64(len(data)))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := req.ExistingID
	if id == "" {
		id = m.allocID()
	}
	item := RemoteItem{
		ID:           id,
		ParentID:     req.ParentID,
		Name:         req.Name,
		RelPath:      req.RelPath,
		IsDir:        false,
		Size:         int64(len(data)),
		MD5:          m.md5Bytes(data),
		ModifiedTime: req.ModTime,
		CreatedTime:  time.Now(),
		Revision:     fmt.Sprintf("rev-%d", m.changeSeq+1),
		OriginDevice: req.OriginDevice,
	}
	m.files[id] = &memRemoteFile{item: item, data: data}
	m.changeSeq++
	return item, nil
}

func (m *mockProvider) DownloadFile(ctx context.Context, req DownloadRequest) error {
	m.mu.Lock()
	f, ok := m.files[req.RemoteID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("remote file %s not found", req.RemoteID)
	}
	data := append([]byte(nil), f.data...)
	mtime := f.item.ModifiedTime
	m.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(req.DestPath), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(req.DestPath, data, 0644); err != nil {
		return err
	}
	if !mtime.IsZero() {
		_ = os.Chtimes(req.DestPath, mtime, mtime)
	}
	if req.OnProgress != nil {
		req.OnProgress(int64(len(data)), int64(len(data)))
	}
	return nil
}

func (m *mockProvider) TrashFile(ctx context.Context, fileID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f, ok := m.files[fileID]; ok {
		f.item.Trashed = true
		m.trashed = append(m.trashed, fileID)
		m.changeSeq++
	}
	return nil
}

func (m *mockProvider) putRemote(parentID, name, device string, data []byte, mtime time.Time) RemoteItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.allocID()
	item := RemoteItem{
		ID:           id,
		ParentID:     parentID,
		Name:         name,
		Size:         int64(len(data)),
		MD5:          m.md5Bytes(data),
		ModifiedTime: mtime,
		CreatedTime:  mtime,
		Revision:     fmt.Sprintf("rev-%d", m.changeSeq+1),
		OriginDevice: device,
	}
	m.files[id] = &memRemoteFile{item: item, data: append([]byte(nil), data...)}
	m.changeSeq++
	return item
}

func TestTransferSpeedUsesChunkDuration(t *testing.T) {
	start := time.Unix(1_000, 0)
	const chunk = 8 << 20
	for _, tc := range []struct {
		name       string
		chunkTime  time.Duration
		afterChunk time.Duration
		want       float64
	}{
		{name: "insufficient time", chunkTime: 250 * time.Millisecond},
		{name: "first chunk", chunkTime: 2 * time.Second, want: chunk / 2},
		{name: "chunk longer than the window", chunkTime: 16 * time.Second, want: chunk / 16},
		{name: "waiting for the next chunk", chunkTime: 16 * time.Second, afterChunk: 2 * time.Second, want: chunk / 32},
		{name: "stalled", chunkTime: 16 * time.Second, afterChunk: 4 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			end := start.Add(tc.chunkTime)
			e := Engine{speedStartedAt: start, activeUploads: 1}
			e.samples.RecordDelta(end, chunk, tc.chunkTime, DirectionUpload, transferSpeedWindow)
			if got := e.computeSpeedLocked(end.Add(tc.afterChunk)); got != tc.want {
				t.Fatalf("speed = %v B/s, want %v B/s", got, tc.want)
			}
		})
	}
}

func TestTransferSpeedSeparatesProgressAndDirection(t *testing.T) {
	start := time.Unix(1_000, 0)
	now := start.Add(2 * time.Second)
	e := Engine{
		activeUploads:   1,
		activeDownloads: 1,
		speedStartedAt:  start,
		inflightBytes:   make(map[string]int64),
	}
	e.recordTransferProgress("upload", "photo.jpg", DirectionUpload, 8<<20)
	if got := e.computeSpeedLocked(now); e.bytesDone != 8<<20 || got != 0 {
		t.Fatalf("resume offset: progress = %d bytes, speed = %v B/s", e.bytesDone, got)
	}
	e.samples.RecordDelta(now, 4<<20, 2*time.Second, DirectionUpload, transferSpeedWindow)
	e.samples.RecordDelta(now, 2<<20, 0, DirectionDownload, transferSpeedWindow)
	if got := e.computeSpeedLocked(now); got != 3<<20 {
		t.Fatalf("combined upload and download speed = %v B/s", got)
	}
	e.activeDownloads = 0
	if got := e.computeSpeedLocked(now); got != 2<<20 {
		t.Fatalf("upload-only speed = %v B/s", got)
	}
}

func TestEngineTracksManualSyncQueuedBehindAutomaticSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := DefaultConfig()
	pair := cfg.UpsertPair(SyncPair{LocalRoot: t.TempDir(), RemoteRootName: "Archive", Enabled: true})

	snapshots := make(chan EngineSnapshot, 32)
	finishAutomatic := make(chan struct{})
	var firstAutomatic sync.Once
	engine := NewEngine(EngineOptions{
		Config:   cfg,
		Provider: newMockProvider(),
		OnSnapshot: func(snap EngineSnapshot) {
			select {
			case snapshots <- snap:
			case <-ctx.Done():
				return
			}
			if snap.Phase == PhaseSyncing && snap.ManualSync == ManualSyncNone {
				firstAutomatic.Do(func() {
					select {
					case <-finishAutomatic:
					case <-ctx.Done():
					}
				})
			}
		},
	})
	t.Cleanup(func() {
		cancel()
		engine.Stop()
	})
	waitFor := func(phase SyncPhase, manual ManualSyncStage) {
		t.Helper()
		for {
			select {
			case snap := <-snapshots:
				if snap.Phase == phase && snap.ManualSync == manual {
					return
				}
			case <-ctx.Done():
				t.Fatalf("timed out waiting for sync phase %v and manual stage %v", phase, manual)
			}
		}
	}

	engine.Start(ctx)
	waitFor(PhaseSyncing, ManualSyncNone)
	if snap := engine.RequestManualSync(pair.ID); snap.ManualSync != ManualSyncPending || snap.Phase != PhaseSyncing {
		t.Fatalf("expected the manual request to queue during automatic sync, got %+v", snap)
	}
	close(finishAutomatic)
	waitFor(PhaseSyncing, ManualSyncRunning)
	waitFor(PhaseIdle, ManualSyncNone)

	engine.SyncPairNow(pair.ID)
	waitFor(PhaseSyncing, ManualSyncNone)
	waitFor(PhaseIdle, ManualSyncNone)
}

func TestEngineMultiDeviceSyncAndConflictResolution(t *testing.T) {
	ctx := context.Background()
	prov := newMockProvider()
	appRoot, _ := prov.EnsureAppRoot(ctx)
	pairFolder, _ := prov.EnsurePairFolder(ctx, appRoot.ID, "A7C-Archive")

	dirA := t.TempDir()
	dirB := t.TempDir()

	storeA, err := OpenStore(filepath.Join(t.TempDir(), "syncA.sqlite3"))
	if err != nil {
		t.Fatalf("OpenStore A: %v", err)
	}
	defer storeA.Close()

	storeB, err := OpenStore(filepath.Join(t.TempDir(), "syncB.sqlite3"))
	if err != nil {
		t.Fatalf("OpenStore B: %v", err)
	}
	defer storeB.Close()

	// Device A adds a photo in a subfolder.
	subA := filepath.Join(dirA, "2026-12-02")
	if err := os.MkdirAll(subA, 0755); err != nil {
		t.Fatal(err)
	}
	photoA := filepath.Join(subA, "DSC04810.JPG")
	if err := os.WriteFile(photoA, []byte("original-jpeg-v1"), 0644); err != nil {
		t.Fatal(err)
	}

	cfgA := DefaultConfig()
	cfgA.DeviceName = "Mac Studio"
	cfgA.Pairs = []SyncPair{{
		ID:             "pair-a",
		LocalRoot:      dirA,
		RemoteRootID:   pairFolder.ID,
		RemoteRootName: "A7C-Archive",
		Mode:           ModeMirror,
		Enabled:        true,
	}}

	engA := NewEngine(EngineOptions{Store: storeA, Provider: prov, Config: cfgA})
	if err := engA.RunOnce(ctx, ""); err != nil {
		t.Fatalf("engA initial RunOnce failed: %v", err)
	}
	if st := engA.FileState(photoA); st != FileStateSynced {
		t.Fatalf("expected photoA FileStateSynced, got %v", st)
	}

	// Device B pulls everything from Google Drive to its own local folder.
	cfgB := DefaultConfig()
	cfgB.DeviceName = "MacBook Air"
	cfgB.Pairs = []SyncPair{{
		ID:             "pair-b",
		LocalRoot:      dirB,
		RemoteRootID:   pairFolder.ID,
		RemoteRootName: "A7C-Archive",
		Mode:           ModeMirror,
		Enabled:        true,
	}}
	var localChangedB bool
	engB := NewEngine(EngineOptions{
		Store:    storeB,
		Provider: prov,
		Config:   cfgB,
		OnLocalChanged: func(root string) {
			if root == dirB {
				localChangedB = true
			}
		},
	})
	if err := engB.RunOnce(ctx, ""); err != nil {
		t.Fatalf("engB initial RunOnce failed: %v", err)
	}
	if !localChangedB {
		t.Fatal("expected OnLocalChanged on Device B after download")
	}
	photoB := filepath.Join(dirB, "2026-12-02", "DSC04810.JPG")
	gotB, err := os.ReadFile(photoB)
	if err != nil {
		t.Fatalf("read photoB: %v", err)
	}
	if string(gotB) != "original-jpeg-v1" {
		t.Fatalf("unexpected photoB content: %q", string(gotB))
	}

	// Simulate two-sided conflicting edits on A and B.
	time.Sleep(15 * time.Millisecond)
	if err := os.WriteFile(photoB, []byte("edited-on-macbook-air"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := engB.RunOnce(ctx, ""); err != nil {
		t.Fatalf("engB push edit failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	if err := os.WriteFile(photoA, []byte("edited-on-mac-studio"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := engA.RunOnce(ctx, ""); err != nil {
		t.Fatalf("engA conflict detect RunOnce failed: %v", err)
	}

	snapA := engA.Snapshot()
	if snapA.Phase != PhaseConflict || len(snapA.Conflicts) != 1 {
		t.Fatalf("expected PhaseConflict with 1 conflict, got phase=%v conflicts=%d", snapA.Phase, len(snapA.Conflicts))
	}

	// Resolve with ResolveKeepBoth -> original path gets remote, local copy preserved with conflict suffix.
	if err := engA.ResolveConflict(ctx, snapA.Conflicts[0].ID, ResolveKeepBoth); err != nil {
		t.Fatalf("ResolveConflict(keep_both) failed: %v", err)
	}
	snapA = engA.Snapshot()
	if len(snapA.Conflicts) != 0 {
		t.Fatalf("expected 0 conflicts after resolve, got %d", len(snapA.Conflicts))
	}
	gotA, _ := os.ReadFile(photoA)
	if string(gotA) != "edited-on-macbook-air" {
		t.Fatalf("expected original path to hold remote copy, got %q", string(gotA))
	}
	entries, _ := os.ReadDir(subA)
	if len(entries) != 2 {
		t.Fatalf("expected 2 files in subA after keep_both, got %d", len(entries))
	}
}

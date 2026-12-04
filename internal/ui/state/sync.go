package state

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"lightdesk/internal/server"
	"lightdesk/internal/server/platform"
	ldsync "lightdesk/internal/sync"
	"lightdesk/internal/sync/gdrive"
)

// SyncState holds Google Drive cloud synchronization configuration, live engine snapshots,
// and UI interaction state for the fused Settings tab, bottom-left ring, and Conflict dialog.
type SyncState struct {
	Config         ldsync.Config
	Snapshot       ldsync.EngineSnapshot
	RemoteFolders  []ldsync.RemoteFolder
	Devices        []ldsync.DeviceRecord
	LoadingDevices bool
	DeviceError    string

	LoadingFolders bool
	AuthBusy       bool
	AuthErr        string

	ProxyTesting bool
	ProxyTestOK  bool
	ProxyTestMsg string

	ConflictDialogOpen  bool
	ResolvingConflictID string
	ConflictErr         string

	AddPairOpen   bool
	AddPairLocal  string
	AddPairRemote string
	AddPairMode   ldsync.SyncMode
	AddPairErr    string

	OAuthConfigOpen    bool
	OAuthSecretVisible bool

	// ProviderFactory optionally overrides provider construction (useful in tests).
	ProviderFactory func(cfg ldsync.Config, tokenFile string) ldsync.RemoteProvider

	userDataDir      string
	configFile       string
	dbFile           string
	tokenFile        string
	store          *ldsync.Store
	provider       ldsync.RemoteProvider
	engine         *ldsync.Engine
	authEpoch      uint64
	deviceSession  *syncDeviceSession
	deviceRequests sync.Mutex
}

func newSyncState() SyncState {
	cfg := ldsync.DefaultConfig()
	return SyncState{
		Config:      cfg,
		AddPairMode: ldsync.ModeMirror,
		Snapshot: ldsync.EngineSnapshot{
			Phase:      ldsync.PhaseDisabled,
			FileStates: make(map[string]ldsync.FileSyncState),
		},
	}
}

func (a *Browser) loadSyncConfig() error {
	if a.Sync.configFile == "" {
		return nil
	}
	cfg, err := ldsync.ReadConfig(a.Sync.configFile)
	if err != nil {
		return err
	}
	cfg.Normalize()
	a.Sync.Config = cfg
	return nil
}

func (a *Browser) saveSyncConfig() {
	a.Sync.Config.Normalize()
	if a.Sync.configFile != "" {
		if err := ldsync.WriteConfig(a.Sync.configFile, a.Sync.Config); err != nil {
			a.Status = "无法保存云盘同步配置 · " + err.Error()
		}
	}
	if gp, ok := a.Sync.provider.(*gdrive.Provider); ok {
		gp.UpdateConfig(a.Sync.Config.OAuthClientID, a.Sync.Config.OAuthClientSecret, a.Sync.Config.Proxy)
	}
	if a.Sync.engine != nil {
		a.Sync.engine.UpdateConfig(a.Sync.Config)
	}
}

func (a *Browser) createSyncProvider() ldsync.RemoteProvider {
	if a.Sync.ProviderFactory != nil {
		return a.Sync.ProviderFactory(a.Sync.Config, a.Sync.tokenFile)
	}
	return gdrive.NewProvider(gdrive.Options{
		ClientID:     a.Sync.Config.OAuthClientID,
		ClientSecret: a.Sync.Config.OAuthClientSecret,
		TokenFile:    a.Sync.tokenFile,
		UseKeychain:  true,
		Proxy:        a.Sync.Config.Proxy,
	})
}

// StartCloudSync opens sync.sqlite3 and starts the background Google Drive sync engine.
func (a *Browser) StartCloudSync() {
	if a.Sync.engine != nil {
		return
	}
	if a.Sync.dbFile != "" {
		store, err := ldsync.OpenStore(a.Sync.dbFile)
		if err != nil {
			a.Sync.AuthErr = "无法打开同步状态库：" + err.Error()
		} else {
			a.Sync.store = store
		}
	}
	a.Sync.provider = a.createSyncProvider()
	if a.Sync.provider != nil && a.Sync.provider.IsAuthenticated() && !a.Sync.Config.Account.Connected {
		a.Sync.Config.Account.Connected = true
	}

	opts := ldsync.EngineOptions{
		Store:     a.Sync.store,
		Provider:  a.Sync.provider,
		Config:    a.Sync.Config,
		TrashFile: platform.TrashFile,
		OnSnapshot: func(snap ldsync.EngineSnapshot) {
			a.postUpdate(func() {
				a.Sync.Snapshot = snap
			})
		},
		OnLocalChanged: func(localRoot string) {
			a.postUpdate(func() {
				a.handleSyncLocalChanged(localRoot)
			})
		},
	}
	if _, ok := a.Sync.provider.(ldsync.DeviceRegistry); ok {
		opts.OnDeviceSync = func(_, deviceID string) {
			a.postUpdate(func() {
				if session := a.Sync.deviceSession; session != nil && deviceID == a.Sync.Config.DeviceID {
					notifyDeviceSession(session.changed)
				}
			})
		}
	}
	eng := ldsync.NewEngine(opts)
	a.Sync.engine = eng
	a.Sync.Snapshot = eng.Snapshot()
	eng.Start(a.Ctx)

	if a.Sync.provider != nil && a.Sync.provider.IsAuthenticated() {
		a.RefreshSyncAccountAndFolders()
		a.RefreshSyncDevices()
	}
}

// CloseCloudSync stops the background sync engine and closes sync.sqlite3.
func (a *Browser) CloseCloudSync() {
	a.clearSyncDevices()
	if a.Sync.engine != nil {
		a.Sync.engine.Stop()
		a.Sync.engine = nil
	}
	if a.Sync.store != nil {
		_ = a.Sync.store.Close()
		a.Sync.store = nil
	}
}

func (a *Browser) postUpdate(fn func()) {
	if a.Update != nil {
		a.Update(fn)
		return
	}
	fn()
}

func (a *Browser) handleSyncLocalChanged(localRoot string) {
	a.NotifyLocalRootChanged(localRoot)
}

// OpenSyncSettings opens the unified Settings sheet directly on the 云盘同步 tab.
func (a *Browser) OpenSyncSettings() {
	a.Search.IndexPopoverOpen = false
	a.Sync.ConflictDialogOpen = false
	a.Search.DialogTab = SearchTabSync
	a.Search.DetailsOpen = true
	a.RefreshSyncDevices()
	if a.Sync.provider != nil && a.Sync.provider.IsAuthenticated() && len(a.Sync.RemoteFolders) == 0 && !a.Sync.LoadingFolders {
		a.RefreshSyncAccountAndFolders()
	}
}

// OpenSyncConflictDialog opens the dedicated Sync Conflict resolution glass dialog
// (separate from Settings, triggered from the bottom-left activity popover).
func (a *Browser) OpenSyncConflictDialog() {
	a.Search.IndexPopoverOpen = false
	a.Search.DetailsOpen = false
	a.Sync.ConflictErr = ""
	a.Sync.ConflictDialogOpen = true
}

// DismissSyncConflictDialog closes the Sync Conflict resolution dialog.
func (a *Browser) DismissSyncConflictDialog() {
	a.Sync.ConflictDialogOpen = false
	a.Sync.ConflictErr = ""
}

// AvailableSyncLocalDirs returns candidate local album directories driven by the currently
// opened album (a.Root) and recently opened album history (a.History.Paths).
func (a *Browser) AvailableSyncLocalDirs() []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if !seen[clean] {
			seen[clean] = true
			dirs = append(dirs, clean)
		}
	}
	if !a.SystemPhotos.Active && a.Root != "" {
		add(a.Root)
	}
	for _, p := range a.History.Paths {
		add(p)
	}
	return dirs
}

// UnboundSyncLocalDirs returns opened/recent album directories that are not yet bound to a pair.
func (a *Browser) UnboundSyncLocalDirs() []string {
	bound := make(map[string]bool, len(a.Sync.Config.Pairs))
	for _, p := range a.Sync.Config.Pairs {
		bound[filepath.Clean(p.LocalRoot)] = true
	}
	var out []string
	for _, d := range a.AvailableSyncLocalDirs() {
		if !bound[d] {
			out = append(out, d)
		}
	}
	return out
}

// BeginAddSyncPair opens the inline Add Pair form prefilled with the best unbound album folder.
func (a *Browser) BeginAddSyncPair() {
	a.Sync.AddPairOpen = true
	a.Sync.AddPairErr = ""
	a.Sync.AddPairMode = ldsync.ModeMirror
	candidates := a.UnboundSyncLocalDirs()
	if len(candidates) == 0 {
		candidates = a.AvailableSyncLocalDirs()
	}
	if len(candidates) > 0 {
		a.Sync.AddPairLocal = candidates[0]
		a.Sync.AddPairRemote = filepath.Base(candidates[0])
	} else {
		a.Sync.AddPairLocal = ""
		a.Sync.AddPairRemote = ""
	}
}

// CancelAddSyncPair closes the inline Add Pair form.
func (a *Browser) CancelAddSyncPair() {
	a.Sync.AddPairOpen = false
	a.Sync.AddPairErr = ""
}

// SelectAddPairLocal sets the candidate local folder and auto-suggests the matching remote folder name.
func (a *Browser) SelectAddPairLocal(localPath string) {
	clean := filepath.Clean(strings.TrimSpace(localPath))
	a.Sync.AddPairLocal = clean
	a.Sync.AddPairErr = ""
	if clean != "" && clean != "." {
		a.Sync.AddPairRemote = filepath.Base(clean)
	}
}

// PickCustomSyncLocalDir opens the native macOS directory chooser to pick a local folder for sync binding.
func (a *Browser) PickCustomSyncLocalDir() {
	if a.Picking {
		return
	}
	a.Picking = true
	opts := mygo.OpenDialogOptions{
		Parent:            a.Window,
		Directory:         true,
		CreateDirectories: true,
		Title:             "选择要绑定同步的本地相册目录",
	}
	if a.Root != "" && !a.SystemPhotos.Active {
		opts.DefaultPath = a.Root
	} else {
		opts.DefaultPath, _ = os.UserHomeDir()
	}
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		a.postUpdate(func() {
			a.Picking = false
			if err != nil {
				a.Sync.AddPairErr = err.Error()
				return
			}
			if len(paths) > 0 {
				a.SelectAddPairLocal(paths[0])
			}
		})
	}()
}

// ConfirmAddSyncPair validates and persists a new local <-> remote directory mapping pair.
func (a *Browser) ConfirmAddSyncPair() {
	local := strings.TrimSpace(a.Sync.AddPairLocal)
	if local == "" {
		a.Sync.AddPairErr = "请先选择一个本机相册目录"
		return
	}
	cleanLocal := filepath.Clean(local)
	if _, exists := a.Sync.Config.FindPairByLocal(cleanLocal); exists {
		a.Sync.AddPairErr = "该本地目录已绑定同步，请直接修改现有映射对"
		return
	}
	remoteName := strings.TrimSpace(a.Sync.AddPairRemote)
	remoteName = strings.TrimPrefix(remoteName, gdrive.DefaultRootFolderName+"/")
	remoteName = strings.TrimPrefix(remoteName, gdrive.DefaultRootFolderName+" / ")
	remoteName = strings.TrimSpace(remoteName)
	if remoteName == "" {
		remoteName = filepath.Base(cleanLocal)
	}
	var remoteID string
	for _, rf := range a.Sync.RemoteFolders {
		if rf.Name == remoteName || rf.FullPath == a.Sync.AddPairRemote {
			remoteID = rf.ID
			remoteName = rf.Name
			break
		}
	}
	pair := ldsync.SyncPair{
		LocalRoot:      cleanLocal,
		RemoteRootID:   remoteID,
		RemoteRootName: remoteName,
		Mode:           a.Sync.AddPairMode.Normalize(),
		Enabled:        true,
	}
	saved := a.Sync.Config.UpsertPair(pair)
	a.Sync.AddPairOpen = false
	a.Sync.AddPairErr = ""
	a.saveSyncConfig()
	if a.Sync.engine != nil && a.SyncConnected() {
		a.Sync.engine.SyncPairNow(saved.ID)
	}
}

// SetSyncPairMode updates the sync direction mode for a bound directory pair.
func (a *Browser) SetSyncPairMode(pairID string, mode ldsync.SyncMode) {
	for i := range a.Sync.Config.Pairs {
		if a.Sync.Config.Pairs[i].ID == pairID {
			a.Sync.Config.Pairs[i].Mode = mode.Normalize()
			a.saveSyncConfig()
			return
		}
	}
}

// ToggleSyncPairEnabled enables or disables sync for a bound directory pair.
func (a *Browser) ToggleSyncPairEnabled(pairID string) {
	for i := range a.Sync.Config.Pairs {
		if a.Sync.Config.Pairs[i].ID == pairID {
			a.Sync.Config.Pairs[i].Enabled = !a.Sync.Config.Pairs[i].Enabled
			enabled := a.Sync.Config.Pairs[i].Enabled
			a.saveSyncConfig()
			if enabled && a.Sync.engine != nil && a.SyncConnected() {
				a.Sync.engine.SyncPairNow(pairID)
			}
			return
		}
	}
}

// RemoveSyncPair removes a directory mapping pair and clears its local sync baseline.
func (a *Browser) RemoveSyncPair(pairID string) {
	if !a.Sync.Config.RemovePair(pairID) {
		return
	}
	if a.Sync.store != nil {
		_ = a.Sync.store.DeletePairData(context.Background(), pairID)
	}
	a.saveSyncConfig()
	if a.Sync.engine != nil {
		a.Sync.Snapshot = a.Sync.engine.Snapshot()
	}
}

// SetSyncSafeDelete toggles safe delete protection (default true).
func (a *Browser) SetSyncSafeDelete(enabled bool) {
	a.Sync.Config.SafeDelete = enabled
	a.saveSyncConfig()
}

// SetSyncProxy updates proxy mode and optional custom proxy address.
func (a *Browser) SetSyncProxy(mode ldsync.ProxyMode, addr string) {
	a.Sync.Config.Proxy.Mode = mode.Normalize()
	a.Sync.Config.Proxy.Address = strings.TrimSpace(addr)
	a.Sync.ProxyTestMsg = ""
	a.saveSyncConfig()
}

// SetSyncUploadConcurrency updates the concurrent upload worker count.
func (a *Browser) SetSyncUploadConcurrency(n int) {
	a.Sync.Config.UploadConcurrency = n
	a.saveSyncConfig()
}

// SetSyncChunkSizeMB updates the resumable upload chunk size (8 or 16 MiB).
func (a *Browser) SetSyncChunkSizeMB(mb int) {
	a.Sync.Config.ChunkSizeMB = mb
	a.saveSyncConfig()
}

// SaveSyncOAuthCredentials persists optional user-provided Google OAuth Desktop credentials.
func (a *Browser) SaveSyncOAuthCredentials(clientID, clientSecret string) {
	clientID, clientSecret = strings.TrimSpace(clientID), strings.TrimSpace(clientSecret)
	if a.Sync.Config.OAuthClientID == clientID && a.Sync.Config.OAuthClientSecret == clientSecret {
		return
	}
	a.syncAuthenticationChanging()
	a.Sync.Config.OAuthClientID = clientID
	a.Sync.Config.OAuthClientSecret = clientSecret
	a.Sync.AuthErr = ""
	a.saveSyncConfig()
	a.RefreshSyncDevices()
}

// SignInGoogleDrive starts interactive OAuth 2.0 PKCE loopback login in the background.
func (a *Browser) SignInGoogleDrive() {
	if a.Sync.AuthBusy {
		return
	}
	if id, _ := gdrive.ResolveCredentials(a.Sync.Config.OAuthClientID, a.Sync.Config.OAuthClientSecret); id == "" {
		a.Sync.OAuthConfigOpen = true
		a.Sync.AuthErr = "请先在下方填写 Google Drive 桌面应用 OAuth Client ID（或设置环境变量 LIGHTDESK_GDRIVE_CLIENT_ID）"
		return
	}
	if a.Sync.provider == nil {
		a.Sync.provider = a.createSyncProvider()
		if a.Sync.engine != nil {
			a.Sync.engine.SetProvider(a.Sync.provider)
		}
	}
	if gp, ok := a.Sync.provider.(*gdrive.Provider); ok {
		gp.UpdateConfig(a.Sync.Config.OAuthClientID, a.Sync.Config.OAuthClientSecret, a.Sync.Config.Proxy)
	}
	a.syncAuthenticationChanging()
	a.Sync.AuthBusy = true
	a.Sync.AuthErr = ""
	prov := a.Sync.provider
	a.Jobs.Go(func() {
		ctx, cancel := context.WithTimeout(a.Ctx, 3*time.Minute)
		defer cancel()
		acct, err := prov.Authenticate(ctx)
		if err == nil {
			if root, rErr := prov.EnsureAppRoot(ctx); rErr == nil {
				acct.RootFolderID = root.ID
			}
		}
		a.postUpdate(func() {
			a.Sync.AuthBusy = false
			if err != nil {
				a.Sync.AuthErr = err.Error()
				a.RefreshSyncDevices()
				return
			}
			a.Sync.Config.Account = acct
			a.Sync.AuthErr = ""
			a.saveSyncConfig()
			a.RefreshSyncAccountAndFolders()
			a.RefreshSyncDevices()
			if a.Sync.engine != nil {
				a.Sync.engine.SetDeviceAccount(acct.Email)
				a.Sync.engine.SyncNow()
			}
		})
	})
}

// SignOutGoogleDrive clears stored Google Drive credentials.
func (a *Browser) SignOutGoogleDrive() {
	if a.Sync.AuthBusy {
		return
	}
	prov := a.Sync.provider
	a.syncAuthenticationChanging()
	if a.Sync.engine != nil {
		a.Sync.engine.Pause()
	}
	a.Sync.Config.Account = ldsync.AccountInfo{}
	a.Sync.RemoteFolders = nil
	a.Sync.AuthErr = ""
	a.saveSyncConfig()
	if prov != nil {
		a.Sync.AuthBusy = true
		a.Jobs.Go(func() {
			_ = prov.SignOut(context.Background())
			a.postUpdate(func() {
				a.Sync.AuthBusy = false
				if a.Sync.engine != nil {
					a.Sync.engine.Resume()
					a.Sync.Snapshot = a.Sync.engine.Snapshot()
				}
			})
		})
	}
}

// RefreshSyncAccountAndFolders reloads Google Drive storage quota and remote pair folders.
func (a *Browser) RefreshSyncAccountAndFolders() {
	prov := a.Sync.provider
	if prov == nil || !prov.IsAuthenticated() || a.Sync.LoadingFolders || a.Sync.AuthBusy {
		return
	}
	a.Sync.LoadingFolders = true
	epoch := a.Sync.authEpoch
	a.Jobs.Go(func() {
		ctx, cancel := context.WithTimeout(a.Ctx, 25*time.Second)
		defer cancel()
		acct, acctErr := prov.GetAccountInfo(ctx)
		appRoot, rootErr := prov.EnsureAppRoot(ctx)
		var folders []ldsync.RemoteFolder
		if rootErr == nil {
			acct.RootFolderID = appRoot.ID
			if list, err := prov.ListPairFolders(ctx, appRoot.ID); err == nil {
				folders = list
			}
		}
		a.postUpdate(func() {
			if epoch != a.Sync.authEpoch {
				return
			}
			a.Sync.LoadingFolders = false
			if acctErr == nil {
				a.Sync.Config.Account = acct
				a.saveSyncConfig()
				if a.Sync.engine != nil && acct.Connected && acct.Email != "" {
					a.Sync.engine.SetDeviceAccount(acct.Email)
				}
			}
			if folders != nil {
				a.Sync.RemoteFolders = folders
			}
		})
	})
}

// TestSyncProxy probes connectivity to Google Drive through the currently configured proxy.
func (a *Browser) TestSyncProxy() {
	if a.Sync.ProxyTesting {
		return
	}
	if a.Sync.provider == nil {
		a.Sync.provider = a.createSyncProvider()
	}
	if gp, ok := a.Sync.provider.(*gdrive.Provider); ok {
		gp.UpdateConfig(a.Sync.Config.OAuthClientID, a.Sync.Config.OAuthClientSecret, a.Sync.Config.Proxy)
	}
	a.Sync.ProxyTesting = true
	a.Sync.ProxyTestOK = false
	a.Sync.ProxyTestMsg = "正在测试 Google Drive 连通性…"
	prov := a.Sync.provider
	a.Jobs.Go(func() {
		ctx, cancel := context.WithTimeout(a.Ctx, 12*time.Second)
		defer cancel()
		start := time.Now()
		err := prov.TestConnection(ctx)
		elapsed := time.Since(start).Round(time.Millisecond)
		a.postUpdate(func() {
			a.Sync.ProxyTesting = false
			if err != nil {
				a.Sync.ProxyTestOK = false
				a.Sync.ProxyTestMsg = "连接失败：" + err.Error()
			} else {
				a.Sync.ProxyTestOK = true
				a.Sync.ProxyTestMsg = fmt.Sprintf("Google Drive 连通正常（%s）", elapsed)
			}
		})
	})
}

// TriggerSyncNow triggers an immediate sync pass across all enabled pairs.
func (a *Browser) TriggerSyncNow() {
	if a.Sync.engine != nil {
		if a.Sync.Snapshot.Paused {
			a.Sync.engine.Resume()
		} else {
			a.Sync.engine.SyncNow()
		}
	}
}

// TriggerPairSyncNow triggers an immediate sync pass for a single directory pair.
func (a *Browser) TriggerPairSyncNow(pairID string) {
	if a.Sync.engine != nil {
		a.Sync.engine.SyncPairNow(pairID)
	}
}

// PauseCloudSync pauses background synchronization.
func (a *Browser) PauseCloudSync() {
	if a.Sync.engine != nil {
		a.Sync.engine.Pause()
	}
}

// ResumeCloudSync resumes background synchronization.
func (a *Browser) ResumeCloudSync() {
	if a.Sync.engine != nil {
		a.Sync.engine.Resume()
	}
}

// ResolveSyncConflict resolves one pending conflict asynchronously and updates UI state.
func (a *Browser) ResolveSyncConflict(conflictID string, resolution ldsync.ConflictResolution) {
	if a.Sync.engine == nil || a.Sync.ResolvingConflictID != "" {
		return
	}
	a.Sync.ResolvingConflictID = conflictID
	a.Sync.ConflictErr = ""
	eng := a.Sync.engine
	a.Jobs.Go(func() {
		err := eng.ResolveConflict(a.Ctx, conflictID, resolution)
		a.postUpdate(func() {
			a.Sync.ResolvingConflictID = ""
			if err != nil {
				a.Sync.ConflictErr = err.Error()
				return
			}
			a.Sync.Snapshot = eng.Snapshot()
			if len(a.Sync.Snapshot.Conflicts) == 0 {
				a.Sync.ConflictDialogOpen = false
			}
		})
	})
}

// ResolveAllSyncConflicts applies a batch resolution to all pending conflicts.
func (a *Browser) ResolveAllSyncConflicts(resolution ldsync.ConflictResolution) {
	if a.Sync.engine == nil || a.Sync.ResolvingConflictID != "" {
		return
	}
	a.Sync.ResolvingConflictID = "*"
	a.Sync.ConflictErr = ""
	eng := a.Sync.engine
	a.Jobs.Go(func() {
		err := eng.ResolveAllConflicts(a.Ctx, resolution)
		a.postUpdate(func() {
			a.Sync.ResolvingConflictID = ""
			if err != nil {
				a.Sync.ConflictErr = err.Error()
				return
			}
			a.Sync.Snapshot = eng.Snapshot()
			if len(a.Sync.Snapshot.Conflicts) == 0 {
				a.Sync.ConflictDialogOpen = false
			}
		})
	})
}

// SyncConnected reports whether a Google Drive account is currently authenticated.
func (a *Browser) SyncConnected() bool {
	if a.Sync.provider != nil && a.Sync.provider.IsAuthenticated() {
		return true
	}
	return a.Sync.Config.Account.Connected && a.Sync.Config.Account.Email != ""
}

// SyncEnabledPairCount returns the number of enabled local <-> remote directory pairs.
func (a *Browser) SyncEnabledPairCount() int {
	n := 0
	for _, p := range a.Sync.Config.Pairs {
		if p.Enabled {
			n++
		}
	}
	return n
}

// SyncConflictCount returns the number of unresolved two-sided conflicts.
func (a *Browser) SyncConflictCount() int {
	return len(a.Sync.Snapshot.Conflicts)
}

// SyncRingActive reports whether Google Drive sync should draw a concentric ring in bottom-left.
func (a *Browser) SyncRingActive() bool {
	switch a.Sync.Snapshot.Phase {
	case ldsync.PhaseSyncing, ldsync.PhasePaused, ldsync.PhaseConflict, ldsync.PhaseError:
		return true
	default:
		return false
	}
}

// SyncIndicatorVisible reports whether the bottom-left activity ring button should be visible for sync.
func (a *Browser) SyncIndicatorVisible() bool {
	if a.SyncRingActive() {
		return true
	}
	return a.SyncConnected() && a.SyncEnabledPairCount() > 0
}

// SidebarSyncCaption returns a concise status fragment shown in the bottom-left Settings subtitle.
func (a *Browser) SidebarSyncCaption() string {
	if !a.SyncConnected() {
		return ""
	}
	snap := a.Sync.Snapshot
	switch snap.Phase {
	case ldsync.PhaseConflict:
		return fmt.Sprintf("Drive %d 项冲突", len(snap.Conflicts))
	case ldsync.PhaseSyncing:
		pct := int(snap.Fraction() * 100)
		if snap.ActiveDownloads > 0 && snap.ActiveUploads == 0 {
			return fmt.Sprintf("Drive 下载中 %d%%", pct)
		}
		return fmt.Sprintf("Drive 同步中 %d%%", pct)
	case ldsync.PhasePaused:
		return "Drive 已暂停"
	case ldsync.PhaseError:
		return "Drive 同步异常"
	default:
		if n := a.SyncEnabledPairCount(); n > 0 {
			return fmt.Sprintf("Drive %d 对已绑定", n)
		}
		return "Drive 已登录"
	}
}

// SidebarBottomCaption combines model search status and Google Drive sync status for the bottom-left bar.
func (a *Browser) SidebarBottomCaption() string {
	modelCap := a.Search.SidebarModelCaption()
	syncCap := a.SidebarSyncCaption()
	if syncCap == "" {
		return modelCap
	}
	if modelCap == "" {
		return syncCap
	}
	return modelCap + " · " + syncCap
}

// PhotoSyncBadge returns the minimal cover badge for a gallery photo card.
// Strictly follows user constraints:
//   - Shows ONLY "未同步", "上传中", or "下载中".
//   - NEVER shows "已同步" or "冲突" on photo covers.
//   - NO upload progress bar on gallery cards.
func (a *Browser) PhotoSyncBadge(photo server.Photo) (label string, transferring bool, show bool) {
	if photo.AssetID != "" || photo.Path == "" {
		return "", false, false
	}
	if !a.SyncConnected() || a.SyncEnabledPairCount() == 0 {
		return "", false, false
	}
	clean := filepath.Clean(photo.Path)
	st, ok := a.Sync.Snapshot.FileStates[clean]
	if !ok {
		// Check if photo lives inside an enabled sync pair; if not tracked yet, treat as unsynced only when pair exists.
		if !a.pathInEnabledSyncPair(clean) {
			return "", false, false
		}
		// Avoid flashing "未同步" before first snapshot is populated if pair never synced.
		return "未同步", false, true
	}
	switch st {
	case ldsync.FileStateUnsynced:
		return "未同步", false, true
	case ldsync.FileStateUploading:
		return "上传中", true, true
	case ldsync.FileStateDownloading:
		return "下载中", true, true
	default:
		// FileStateSynced, FileStateConflict, FileStateNone: show NOTHING on cover!
		return "", false, false
	}
}

func (a *Browser) pathInEnabledSyncPair(cleanAbsPath string) bool {
	for _, p := range a.Sync.Config.Pairs {
		if !p.Enabled || p.LocalRoot == "" {
			continue
		}
		root := filepath.Clean(p.LocalRoot)
		if cleanAbsPath == root || strings.HasPrefix(cleanAbsPath, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// PairStatusFor returns the runtime status snapshot for pairID if available.
func (a *Browser) PairStatusFor(pairID string) (ldsync.PairStatus, bool) {
	idx := slices.IndexFunc(a.Sync.Snapshot.Pairs, func(ps ldsync.PairStatus) bool {
		return ps.PairID == pairID
	})
	if idx < 0 {
		return ldsync.PairStatus{}, false
	}
	return a.Sync.Snapshot.Pairs[idx], true
}

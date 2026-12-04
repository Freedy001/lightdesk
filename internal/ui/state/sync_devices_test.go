package state

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"lightdesk/internal/library"
	ldsync "lightdesk/internal/sync"
)

type testConfigurableProvider struct {
	ldsync.RemoteProvider
	id, secret string
	proxy      ldsync.ProxyConfig
}

func (*testConfigurableProvider) IsAuthenticated() bool { return false }

func (p *testConfigurableProvider) UpdateConfig(id, secret string, proxy ldsync.ProxyConfig) {
	p.id, p.secret, p.proxy = id, secret, proxy
}

func (*testConfigurableProvider) ResolveCredentials(id, secret string) (string, string) {
	return id, secret
}

func (*testConfigurableProvider) HasDefaultCredentials() bool   { return true }
func (*testConfigurableProvider) DefaultRootFolderName() string { return "Test Photos" }

func TestCloudSyncUsesInjectedProviderCapabilities(t *testing.T) {
	a := New(t.Context(), library.New(t.TempDir()))
	a.Update = func(func()) {}
	dir := t.TempDir()
	if err := a.LoadUserData(dir); err != nil {
		t.Fatal(err)
	}
	provider := &testConfigurableProvider{}
	a.Sync.ProviderFactory = func(cfg ldsync.Config, tokenFile string) ldsync.RemoteProvider {
		if cfg.DeviceID != a.Sync.Config.DeviceID || tokenFile != filepath.Join(dir, "gdrive-token.json") {
			t.Fatalf("unexpected factory inputs: device ID %q, token path %q", cfg.DeviceID, tokenFile)
		}
		return provider
	}
	a.StartCloudSync()
	defer a.CloseCloudSync()
	if a.Sync.provider != provider || !a.SyncHasDefaultCredentials() || a.SyncRootFolderName() != "Test Photos" {
		t.Fatal("cloud sync did not use injected provider metadata")
	}
	a.SignInGoogleDrive()
	if !a.Sync.OAuthConfigOpen || a.Sync.AuthErr == "" || a.Sync.AuthBusy {
		t.Fatal("cloud sync did not handle missing resolved credentials")
	}
	a.SaveSyncOAuthCredentials(" client ", " secret ")
	if provider.id != "client" || provider.secret != "secret" || provider.proxy != a.Sync.Config.Proxy {
		t.Fatal("cloud sync did not update the injected provider configuration")
	}
}

func TestSyncDevicePublishCoalescesAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		session := &syncDeviceSession{ctx: ctx, cancel: cancel, refresh: make(chan struct{}, 1), changed: make(chan struct{}, 1)}
		var mu sync.Mutex
		publishedAt := []time.Time{}
		reads := 0
		var reported []error
		go session.run(time.Minute, func(_ context.Context, account, root string, publish bool) (string, string, []ldsync.DeviceRecord, error) {
			mu.Lock()
			defer mu.Unlock()
			if publish {
				publishedAt = append(publishedAt, time.Now())
				if len(publishedAt) == 1 {
					return "acct", "root", nil, errors.New("network unavailable")
				}
			} else {
				reads++
			}
			return "acct", "root", nil, nil
		}, func(_ string, _ []ldsync.DeviceRecord, err error) {
			mu.Lock()
			defer mu.Unlock()
			reported = append(reported, err)
		})
		snapshot := func() ([]time.Time, int, []error) {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(publishedAt), reads, slices.Clone(reported)
		}

		notifyDeviceSession(session.refresh)
		synctest.Wait()
		if times, _, reports := snapshot(); len(times) != 1 || len(reports) != 1 || reports[0] == nil {
			t.Fatalf("first attempt: publishes=%v reports=%v", times, reports)
		}
		notifyDeviceSession(session.changed)
		notifyDeviceSession(session.changed)
		notifyDeviceSession(session.refresh)
		synctest.Wait()
		if times, n, _ := snapshot(); len(times) != 1 || n != 1 {
			t.Fatalf("refresh during cooldown: publishes=%v reads=%d", times, n)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if times, _, reports := snapshot(); len(times) != 2 || times[1].Sub(times[0]) != time.Minute || reports[len(reports)-1] != nil {
			t.Fatalf("coalesced retry: publishes=%v reports=%v", times, reports)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if times, _, _ := snapshot(); len(times) != 2 {
			t.Fatalf("idle timer published: %v", times)
		}
	})
}

type testDeviceAccount struct {
	ldsync.RemoteProvider
	email          string
	root           string
	devices        []ldsync.DeviceRecord
	refresh        func() error
	onRegistration func(ldsync.DeviceRegistration)
}

func (*testDeviceAccount) IsAuthenticated() bool         { return true }
func (*testDeviceAccount) SignOut(context.Context) error { return nil }
func (p *testDeviceAccount) GetAccountInfo(context.Context) (ldsync.AccountInfo, error) {
	return ldsync.AccountInfo{Email: p.email, Connected: true}, nil
}
func (p *testDeviceAccount) EnsureAppRoot(context.Context) (ldsync.RemoteFolder, error) {
	return ldsync.RemoteFolder{ID: p.root}, nil
}
func (*testDeviceAccount) GetStartPageToken(context.Context) (string, error) {
	return "cursor", nil
}
func (*testDeviceAccount) ListTree(context.Context, string) ([]ldsync.RemoteItem, error) {
	return nil, nil
}
func (p *testDeviceAccount) RefreshDevices(_ context.Context, root string, registration *ldsync.DeviceRegistration) ([]ldsync.DeviceRecord, error) {
	if root != p.root {
		return nil, errors.New("unexpected cloud root")
	}
	if p.refresh != nil {
		if err := p.refresh(); err != nil {
			return nil, err
		}
	}
	if registration != nil && p.onRegistration != nil {
		p.onRegistration(*registration)
	}
	return append([]ldsync.DeviceRecord(nil), p.devices...), nil
}

func TestSyncDevicePublishesStoredProgressAfterRestart(t *testing.T) {
	cfg := ldsync.DefaultConfig()
	cfg.UpsertPair(ldsync.SyncPair{LocalRoot: t.TempDir(), RemoteRootID: "album", Enabled: true})
	db := filepath.Join(t.TempDir(), "sync.sqlite3")
	store, err := ldsync.OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	provider := &testDeviceAccount{email: "photos@example.com", root: "drive-root"}
	engine := ldsync.NewEngine(ldsync.EngineOptions{Store: store, Provider: provider, Config: cfg, OnDeviceSync: func(_, _ string) {}})
	engine.SetDeviceAccount(provider.email)
	runErr := engine.RunOnce(t.Context(), "")
	if err := errors.Join(runErr, store.Close()); err != nil {
		t.Fatal(err)
	}

	// The original process stopped after syncing and before publishing.
	ctx, cancel := context.WithCancel(t.Context())
	a := New(ctx, library.New(t.TempDir()))
	reopened, err := ldsync.OpenStore(db)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() {
		cancel()
		a.Jobs.Wait()
		_ = reopened.Close()
	}()
	a.Update = func(func()) {}
	a.Sync.Config = cfg
	a.Sync.store = reopened
	a.Sync.provider = provider
	registrations := make(chan ldsync.DeviceRegistration, 1)
	provider.onRegistration = func(reg ldsync.DeviceRegistration) { registrations <- reg }
	a.RefreshSyncDevices()
	select {
	case reg := <-registrations:
		if reg.Key != ldsync.DeviceKey(cfg.DeviceID) || reg.Progress.FirstSyncAt.IsZero() || !reg.Progress.LastChangedAt.IsZero() {
			t.Fatalf("restart registration = %+v", reg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no registration after restart")
	}
}

func TestSyncDeviceListRefreshAndAccountIsolation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	a := New(ctx, library.New(t.TempDir()))
	defer func() {
		cancel()
		a.Jobs.Wait()
	}()
	updates := make(chan func(), 10)
	a.Update = func(fn func()) { updates <- fn }
	nextUpdate := func() func() {
		t.Helper()
		select {
		case update := <-updates:
			return update
		case <-time.After(3 * time.Second):
			t.Fatal("device update did not arrive")
			return nil
		}
	}
	local := ldsync.DeviceKey(a.Sync.Config.DeviceID)
	now := time.Now()
	calls := 0
	accountA := &testDeviceAccount{email: "a@example.com", root: "root-a", devices: []ldsync.DeviceRecord{
		{Key: "remote-old", Name: "Studio B", LastSyncAt: now.Add(-time.Hour)},
		{Key: "remote-new", Name: "Studio A", LastSyncAt: now},
		{Key: local, Name: "My Mac"},
	}, refresh: func() error {
		calls++
		if calls == 2 {
			return errors.New("Drive unavailable")
		}
		return nil
	}}
	a.Sync.provider = accountA
	a.RefreshSyncDevices()
	nextUpdate()()
	got := a.Sync.Devices
	if len(got) != 3 || got[0].Key != local || got[1].Key != "remote-new" || got[2].Key != "remote-old" {
		t.Fatalf("device order = %+v", got)
	}
	a.RefreshSyncDevices()
	nextUpdate()()
	if len(a.Sync.Devices) != 3 || a.Sync.DeviceError == "" {
		t.Fatalf("refresh lost old entries or error: %+v, %q", a.Sync.Devices, a.Sync.DeviceError)
	}
	a.RefreshSyncDevices()
	stale := nextUpdate()
	a.SignOutGoogleDrive()
	if len(a.Sync.Devices) != 0 || a.Sync.DeviceError != "" {
		t.Fatalf("sign-out left device state: %+v, %q", a.Sync.Devices, a.Sync.DeviceError)
	}
	nextUpdate()()
	a.Sync.provider = &testDeviceAccount{email: "b@example.com", root: "root-b", devices: []ldsync.DeviceRecord{
		{Key: "b", Name: "Other Account"},
	}}
	a.RefreshSyncDevices()
	nextUpdate()()
	stale()
	if len(a.Sync.Devices) != 1 || a.Sync.Devices[0].Key != "b" {
		t.Fatalf("late account A response changed account B: %+v", a.Sync.Devices)
	}
}

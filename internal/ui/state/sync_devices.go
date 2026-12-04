package state

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	ldsync "lightdesk/internal/sync"
)

const devicePublishInterval = time.Minute

type syncDeviceSession struct {
	ctx     context.Context
	cancel  context.CancelFunc
	refresh chan struct{}
	changed chan struct{}
}

func notifyDeviceSession(signal chan struct{}) {
	select {
	case signal <- struct{}{}:
	default:
	}
}

func (a *Browser) clearSyncDevices() {
	s := &a.Sync
	if s.deviceSession != nil {
		s.deviceSession.cancel()
		s.deviceSession = nil
	}
	s.Devices = nil
	s.LoadingDevices = false
	s.DeviceError = ""
}

func (a *Browser) syncAuthenticationChanging() {
	a.clearSyncDevices()
	a.Sync.authEpoch++
	a.Sync.LoadingFolders = false
	if a.Sync.engine != nil {
		a.Sync.engine.SetDeviceAccount("")
	}
}

// RefreshSyncDevices starts registration on the current account or refreshes
// its list. An existing worker also publishes successful syncs from SQLite.
func (a *Browser) RefreshSyncDevices() {
	s := &a.Sync
	registry, ok := s.provider.(ldsync.DeviceRegistry)
	if !ok || s.AuthBusy || a.Ctx.Err() != nil || !s.provider.IsAuthenticated() {
		return
	}
	s.LoadingDevices = true
	s.DeviceError = ""
	if s.deviceSession != nil {
		notifyDeviceSession(s.deviceSession.refresh)
		return
	}

	// Keep the installation ID stable before creating a cloud record.
	if s.configFile != "" {
		if err := ldsync.WriteConfig(s.configFile, s.Config); err != nil {
			s.LoadingDevices = false
			s.DeviceError = "无法保存本机设备标识：" + err.Error()
			return
		}
	}
	ctx, cancel := context.WithCancel(a.Ctx)
	session := &syncDeviceSession{
		ctx: ctx, cancel: cancel, refresh: make(chan struct{}, 1), changed: make(chan struct{}, 1),
	}
	s.deviceSession = session
	provider, store := s.provider, s.store
	registration := ldsync.DeviceRegistration{Key: ldsync.DeviceKey(s.Config.DeviceID), Name: s.Config.DeviceName}
	localKey := registration.Key
	deviceID := s.Config.DeviceID
	notifyDeviceSession(session.refresh)
	a.Jobs.Go(func() {
		session.run(devicePublishInterval, func(ctx context.Context, account, root string, publish bool) (string, string, []ldsync.DeviceRecord, error) {
			s.deviceRequests.Lock()
			defer s.deviceRequests.Unlock()
			if err := ctx.Err(); err != nil {
				return account, root, nil, err
			}
			if root == "" {
				info, err := provider.GetAccountInfo(ctx)
				if err != nil {
					return "", "", nil, err
				}
				account = strings.ToLower(strings.TrimSpace(info.Email))
				if !info.Connected || account == "" {
					return "", "", nil, errors.New("无法确认当前 Google Drive 账号")
				}
				folder, err := provider.EnsureAppRoot(ctx)
				if err != nil {
					return account, "", nil, err
				}
				root = folder.ID
			}
			var desired *ldsync.DeviceRegistration
			if publish {
				desired = &registration
				if store != nil {
					progress, err := store.DeviceProgress(ctx, account, deviceID)
					if err != nil {
						return account, root, nil, err
					}
					registration.Progress = progress
				}
			}
			devices, err := registry.RefreshDevices(ctx, root, desired)
			if err != nil {
				root = ""
			}
			return account, root, devices, err
		}, func(account string, devices []ldsync.DeviceRecord, err error) {
			a.postUpdate(func() {
				if s.deviceSession != session || session.ctx.Err() != nil {
					return
				}
				if account != "" && s.engine != nil {
					s.engine.SetDeviceAccount(account)
				}
				s.LoadingDevices = false
				if err != nil {
					s.DeviceError = "无法刷新同步设备：" + err.Error()
					return
				}
				s.DeviceError = ""
				sortSyncDevices(devices, localKey)
				s.Devices = devices
			})
		})
	})
}

type deviceRefreshFunc func(ctx context.Context, account, root string, publish bool) (string, string, []ldsync.DeviceRecord, error)

func (s *syncDeviceSession) run(interval time.Duration, refresh deviceRefreshFunc, report func(string, []ldsync.DeviceRecord, error)) {
	timer := time.NewTimer(0)
	timer.Stop()
	defer timer.Stop()
	var retry <-chan time.Time
	var lastPublish time.Time
	var account, root string
	dirty := true
	for {
		var readRequested bool
		select {
		case <-s.ctx.Done():
			return
		case <-s.refresh:
			readRequested = true
		case <-s.changed:
			dirty = true
		case <-retry:
			retry = nil
		}

		delay := time.Until(lastPublish.Add(interval))
		publish := dirty && delay <= 0
		if publish || readRequested {
			if publish {
				lastPublish = time.Now()
			}
			requestCtx, cancel := context.WithTimeout(s.ctx, 25*time.Second)
			var devices []ldsync.DeviceRecord
			var err error
			account, root, devices, err = refresh(requestCtx, account, root, publish)
			cancel()
			if s.ctx.Err() != nil {
				return
			}
			if publish && err == nil {
				dirty = false
			}
			report(account, devices, err)
		}
		if dirty {
			timer.Reset(max(0, time.Until(lastPublish.Add(interval))))
			retry = timer.C
		} else {
			timer.Stop()
			retry = nil
		}
	}
}

func sortSyncDevices(devices []ldsync.DeviceRecord, localKey string) {
	slices.SortFunc(devices, func(a, b ldsync.DeviceRecord) int {
		switch {
		case a.Key == b.Key:
			return 0
		case a.Key == localKey:
			return -1
		case b.Key == localKey:
			return 1
		case !a.LastSyncAt.Equal(b.LastSyncAt):
			return b.LastSyncAt.Compare(a.LastSyncAt)
		case a.Name != b.Name:
			return strings.Compare(a.Name, b.Name)
		default:
			return strings.Compare(a.Key, b.Key)
		}
	})
}

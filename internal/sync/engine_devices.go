package sync

import (
	"context"
	"strings"
	"time"
)

type deviceProgressUpdate struct {
	id       string
	progress DeviceProgress
}

// SetDeviceAccount binds device reporting to a verified account. An empty
// account suspends reporting while the application replaces its credentials.
func (e *Engine) SetDeviceAccount(email string) {
	account := strings.ToLower(strings.TrimSpace(email))
	e.mu.Lock()
	suspended := account == ""
	if suspended || (e.deviceAccount != "" && e.deviceAccount != account) {
		e.deviceEpoch++
		e.devicePending = deviceProgressUpdate{}
		e.deviceStoredID = ""
	} else if e.deviceSuspended {
		e.deviceEpoch++
	}
	e.deviceAccount, e.deviceSuspended = account, suspended
	// A pass may finish before the background account lookup on startup.
	// Only write buffered progress after the account has been verified.
	id, saved := e.saveDeviceProgressLocked(context.Background())
	e.mu.Unlock()
	if saved {
		e.onDeviceSync(account, id)
	}
}

func (e *Engine) recordDeviceCompletion(ctx context.Context, deviceID string, epoch uint64, at time.Time, changed bool) {
	if e.store == nil || e.onDeviceSync == nil || ctx.Err() != nil {
		return
	}
	e.mu.Lock()
	if e.deviceEpoch != epoch || e.deviceSuspended || (!changed && e.deviceStoredID == deviceID && e.devicePending.id == "") {
		e.mu.Unlock()
		return
	}
	if e.devicePending.id != deviceID {
		e.devicePending = deviceProgressUpdate{id: deviceID, progress: DeviceProgress{FirstSyncAt: at}}
	}
	if changed && at.After(e.devicePending.progress.LastChangedAt) {
		e.devicePending.progress.LastChangedAt = at
	}
	account := e.deviceAccount
	id, saved := e.saveDeviceProgressLocked(ctx)
	e.mu.Unlock()
	if saved {
		e.onDeviceSync(account, id)
	}
}

func (e *Engine) saveDeviceProgressLocked(ctx context.Context) (string, bool) {
	pending := e.devicePending
	if e.deviceAccount == "" || pending.id == "" {
		return "", false
	}
	saved, err := e.store.recordDeviceProgress(ctx, e.deviceAccount, pending.id, pending.progress)
	if err != nil {
		return "", false
	}
	e.devicePending = deviceProgressUpdate{}
	e.deviceStoredID = pending.id
	return pending.id, saved
}

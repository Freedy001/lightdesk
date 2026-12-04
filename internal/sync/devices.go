package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// DeviceRecord is one installation's entry in the account's cloud registry.
type DeviceRecord struct {
	Key          string
	Name         string
	RegisteredAt time.Time
	LastSyncAt   time.Time
}

type DeviceProgress struct {
	FirstSyncAt   time.Time
	LastChangedAt time.Time
}

type DeviceRegistration struct {
	Key      string
	Name     string
	Progress DeviceProgress
}

// DeviceRegistry is optional. Photo synchronization does not depend on it.
type DeviceRegistry interface {
	// RefreshDevices lists devices under rootID and, when registration is non-nil,
	// reconciles the current installation before returning the list.
	RefreshDevices(ctx context.Context, rootID string, registration *DeviceRegistration) ([]DeviceRecord, error)
}

func DeviceKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func (s *Store) DeviceProgress(ctx context.Context, accountID, deviceID string) (DeviceProgress, error) {
	var first, changed int64
	err := s.db.QueryRowContext(ctx, `
SELECT first_sync_at, last_changed_at FROM sync_device_progress
WHERE account_id = ? AND device_id = ?`, accountID, deviceID).Scan(&first, &changed)
	_, found, err := findRow(struct{}{}, err)
	var progress DeviceProgress
	if err == nil && found {
		progress.FirstSyncAt = time.Unix(first, 0)
		if changed != 0 {
			progress.LastChangedAt = time.Unix(changed, 0)
		}
	}
	return progress, err
}

func (s *Store) recordDeviceProgress(ctx context.Context, accountID, deviceID string, progress DeviceProgress) (bool, error) {
	var changedAt int64
	if !progress.LastChangedAt.IsZero() {
		changedAt = progress.LastChangedAt.Unix()
	}
	result, err := s.db.ExecContext(ctx, `
INSERT INTO sync_device_progress (account_id, device_id, first_sync_at, last_changed_at) VALUES (?, ?, ?, ?)
ON CONFLICT (account_id, device_id) DO UPDATE SET last_changed_at = excluded.last_changed_at
WHERE excluded.last_changed_at > sync_device_progress.last_changed_at`, accountID, deviceID, progress.FirstSyncAt.Unix(), changedAt)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows != 0, err
}

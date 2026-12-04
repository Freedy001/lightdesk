package gdrive

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"lightdesk/internal/sync"
)

const (
	deviceKeyProperty  = "ld_device_key"
	deviceSyncProperty = "ld_last_sync_at"
	deviceMIME         = "application/octet-stream"
)

var _ sync.DeviceRegistry = (*Provider)(nil)

func (p *Provider) RefreshDevices(ctx context.Context, rootID string, registration *sync.DeviceRegistration) ([]sync.DeviceRecord, error) {
	p.deviceMu.Lock()
	defer p.deviceMu.Unlock()

	metaID, err := p.findDeviceFolder(ctx, rootID, ".lightdesk")
	if err != nil || metaID == "" {
		if err == nil && registration != nil {
			err = errors.New("Google Drive 同步元数据目录不可用")
		}
		return nil, err
	}
	var dirID string
	if registration == nil {
		dirID, err = p.findDeviceFolder(ctx, metaID, "devices")
	} else {
		var dir sync.RemoteItem
		dir, err = p.ensureFolder(ctx, metaID, "devices", "", "")
		dirID = dir.ID
	}
	if err != nil || dirID == "" {
		return nil, err
	}
	files, err := p.listFiles(ctx, childQuery(dirID)+" and mimeType = "+driveQuote(deviceMIME))
	if err != nil {
		return nil, err
	}

	type entry struct {
		file   driveFile
		record sync.DeviceRecord
	}
	devices := make(map[string]entry, len(files))
	for _, file := range files {
		key := file.AppProperties[deviceKeyProperty]
		decoded, keyErr := hex.DecodeString(key)
		if keyErr != nil || len(decoded) != 32 || file.ID == "" || file.Trashed || file.MimeType != deviceMIME {
			continue
		}
		lastSync, _ := time.Parse(time.RFC3339, file.AppProperties[deviceSyncProperty])
		current := devices[key]
		if current.file.ID == "" || fileOrder(file, current.file) {
			current.file = file
			current.record = sync.DeviceRecord{
				Key: key, Name: file.Name, RegisteredAt: file.CreatedTime, LastSyncAt: current.record.LastSyncAt,
			}
		}
		if lastSync.After(current.record.LastSyncAt) {
			current.record.LastSyncAt = lastSync
		}
		devices[key] = current
	}

	if registration != nil {
		current := devices[registration.Key]
		saved, err := p.upsertDevice(ctx, dirID, *registration, current.file, current.record)
		if err != nil {
			return nil, err
		}
		devices[saved.Key] = entry{record: saved}
	}
	result := make([]sync.DeviceRecord, 0, len(devices))
	for _, device := range devices {
		result = append(result, device.record)
	}
	return result, nil
}

func (p *Provider) findDeviceFolder(ctx context.Context, parent, name string) (string, error) {
	files, err := p.listFiles(ctx, namedFolderQuery(parent, name))
	if err != nil || len(files) == 0 {
		return "", err
	}
	selected := files[0]
	for _, file := range files[1:] {
		if fileOrder(file, selected) {
			selected = file
		}
	}
	return selected.ID, nil
}

func (p *Provider) upsertDevice(ctx context.Context, parent string, registration sync.DeviceRegistration, file driveFile, current sync.DeviceRecord) (sync.DeviceRecord, error) {
	name := strings.TrimSpace(registration.Name)
	if name == "" {
		name = "LightDesk"
	}
	lastSync := current.LastSyncAt
	if lastSync.IsZero() {
		lastSync = registration.Progress.FirstSyncAt
	}
	if registration.Progress.LastChangedAt.After(lastSync) {
		lastSync = registration.Progress.LastChangedAt
	}
	properties := map[string]string{deviceKeyProperty: registration.Key}
	if !lastSync.IsZero() {
		properties[deviceSyncProperty] = lastSync.UTC().Format(time.RFC3339)
	}
	storedTime := file.AppProperties[deviceSyncProperty]
	if file.ID != "" && file.Name == name && storedTime == properties[deviceSyncProperty] {
		return current, nil
	}

	metadata := map[string]any{"name": name, "appProperties": properties}
	fields := url.Values{"fields": {fileFields}}
	var saved driveFile
	if file.ID == "" {
		var err error
		saved, err = p.createDevice(ctx, parent, registration.Key, fields, metadata)
		if err != nil {
			return sync.DeviceRecord{}, err
		}
	} else {
		if err := p.jsonRequest(ctx, http.MethodPatch, "/files/"+url.PathEscape(file.ID), fields, metadata, &saved); err != nil {
			return sync.DeviceRecord{}, err
		}
	}
	if saved.ID == "" {
		return sync.DeviceRecord{}, errors.New("Google Drive 未返回设备记录 ID")
	}
	return sync.DeviceRecord{Key: registration.Key, Name: name, RegisteredAt: saved.CreatedTime, LastSyncAt: lastSync}, nil
}

func (p *Provider) createDevice(ctx context.Context, parent, key string, fields url.Values, metadata map[string]any) (driveFile, error) {
	var generated struct{ IDs []string }
	if err := p.jsonRequest(ctx, http.MethodGet, "/files/generateIds", url.Values{"count": {"1"}}, nil, &generated); err != nil {
		return driveFile{}, err
	}
	if len(generated.IDs) != 1 || generated.IDs[0] == "" {
		return driveFile{}, errors.New("Google Drive 未分配设备记录 ID")
	}
	id := generated.IDs[0]
	metadata["id"] = id
	metadata["parents"] = []string{parent}
	metadata["mimeType"] = deviceMIME
	var saved driveFile
	err := p.jsonRequest(ctx, http.MethodPost, "/files", fields, metadata, &saved)
	var driveErr *driveError
	if !errors.As(err, &driveErr) || driveErr.status != http.StatusConflict {
		return saved, err
	}
	// The original request may have succeeded before a retry returned 409.
	err = p.jsonRequest(ctx, http.MethodGet, "/files/"+url.PathEscape(id), fields, nil, &saved)
	if err == nil && (saved.ID != id || saved.Trashed || saved.AppProperties[deviceKeyProperty] != key ||
		len(saved.Parents) != 1 || saved.Parents[0] != parent) {
		err = errors.New("Google Drive 返回的设备记录与登记请求不符")
	}
	return saved, err
}

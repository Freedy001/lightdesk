package gdrive

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"lightdesk/internal/sync"
)

func TestDriveDeviceRegistry(t *testing.T) {
	ctx := t.Context()
	created := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	files := map[string]driveFile{
		"metadata": {ID: "metadata", Name: ".lightdesk", Parents: []string{"app"}, MimeType: folderMIME},
	}
	var sequence, deviceCreates, deviceUpdates int
	var mu stdsync.Mutex
	counts := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return deviceCreates, deviceUpdates
	}
	failAfterCreate := true
	server := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/drive/v3/files/generateIds":
			sequence++
			writeJSON(t, w, map[string][]string{"ids": {fmt.Sprintf("device-%d", sequence)}})
		case r.Method == http.MethodGet && r.URL.Path == "/drive/v3/files":
			q := r.URL.Query().Get("q")
			var result []driveFile
			for _, file := range files {
				if len(file.Parents) == 1 && strings.Contains(q, driveQuote(file.Parents[0])+" in parents") &&
					strings.Contains(q, "mimeType = "+driveQuote(file.MimeType)) &&
					(!strings.Contains(q, "name = ") || strings.Contains(q, "name = "+driveQuote(file.Name))) {
					result = append(result, file)
				}
			}
			writeJSON(t, w, map[string][]driveFile{"files": result})
		case r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files":
			var file driveFile
			if err := json.NewDecoder(r.Body).Decode(&file); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			file.CreatedTime = created
			if file.MimeType == folderMIME {
				file.ID = "devices"
			} else {
				if _, exists := files[file.ID]; exists {
					w.WriteHeader(http.StatusConflict)
					return
				}
				deviceCreates++
				if file.ID == "" || len(file.Parents) != 1 || file.Parents[0] != "devices" ||
					file.AppProperties[deviceKeyProperty] == "" {
					t.Errorf("invalid registration: %+v", file)
				}
				if failAfterCreate {
					failAfterCreate = false
					files[file.ID] = file
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
			}
			files[file.ID] = file
			writeJSON(t, w, file)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/drive/v3/files/device-"):
			writeJSON(t, w, files[strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")])
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/drive/v3/files/device-"):
			id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
			file := files[id]
			if err := json.NewDecoder(r.Body).Decode(&file); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			deviceUpdates++
			files[id] = file
			writeJSON(t, w, file)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()

	a := authenticatedProvider(t, server)
	b := authenticatedProvider(t, server)
	devA := sync.DeviceRegistration{Key: sync.DeviceKey("first"), Name: "Studio"}
	devB := sync.DeviceRegistration{Key: sync.DeviceKey("second"), Name: "Studio"}
	refresh := func(provider *Provider, registration *sync.DeviceRegistration) []sync.DeviceRecord {
		t.Helper()
		devices, err := provider.RefreshDevices(ctx, "app", registration)
		if err != nil {
			t.Fatal(err)
		}
		return devices
	}
	if devices := refresh(a, &devA); len(devices) != 1 || !devices[0].RegisteredAt.Equal(created) || !devices[0].LastSyncAt.IsZero() {
		t.Fatalf("unmapped device = %+v", devices)
	}
	if devices := refresh(b, &devB); len(devices) != 2 ||
		!slices.ContainsFunc(devices, func(device sync.DeviceRecord) bool { return device.Key == devA.Key && device.Name == "Studio" }) {
		t.Fatalf("two same-named devices = %+v", devices)
	}
	a = authenticatedProvider(t, server)
	_ = refresh(a, &devA)
	_ = refresh(a, nil)
	if creates, updates := counts(); creates != 2 || updates != 0 {
		t.Fatalf("restart or read wrote records: creates=%d updates=%d", creates, updates)
	}

	synced := created.Add(time.Hour)
	devB.Progress = sync.DeviceProgress{FirstSyncAt: synced}
	_ = refresh(b, &devB)
	devB.Progress.FirstSyncAt = synced.Add(time.Hour)
	_ = refresh(b, &devB)
	devices := refresh(a, nil)
	if _, updates := counts(); updates != 1 || !slices.ContainsFunc(devices, func(device sync.DeviceRecord) bool {
		return device.Key == devB.Key && device.LastSyncAt.Equal(synced)
	}) {
		t.Fatalf("first successful time was not preserved: %+v, updates=%d", devices, updates)
	}
	latest := synced.Add(2 * time.Hour)
	devB.Progress.LastChangedAt = latest
	_ = refresh(b, &devB)
	devB.Progress.LastChangedAt = synced
	_ = refresh(b, &devB)
	devices = refresh(a, nil)
	if _, updates := counts(); updates != 2 || !slices.ContainsFunc(devices, func(device sync.DeviceRecord) bool {
		return device.Key == devB.Key && device.LastSyncAt.Equal(latest)
	}) {
		t.Fatalf("latest successful time was not preserved: %+v, updates=%d", devices, updates)
	}
}

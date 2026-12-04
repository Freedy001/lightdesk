package sync

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSyncConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "sync-config.json")
	cfg, err := ReadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DeviceID == "" || cfg.DeviceName == "" || !cfg.SafeDelete || cfg.Proxy.Mode != ProxySystem ||
		cfg.UploadConcurrency != 2 || cfg.ChunkSizeMB != 8 || cfg.PollIntervalSec != 30 {
		t.Fatalf("default config = %+v", cfg)
	}
	cfg.SafeDelete = false
	cfg.OAuthClientID = "desktop"
	cfg.Proxy = ProxyConfig{Mode: ProxyCustom, Address: "http://localhost:8080"}
	cfg.Pairs = []SyncPair{{ID: "p1", LocalRoot: filepath.Join(t.TempDir(), "Photos"), Enabled: true, Mode: ModePullOnly}}
	if err := WriteConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("permission = %o", info.Mode().Perm())
	}
	got, err := ReadConfig(path)
	if err != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("read = %+v, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadConfig(path); err == nil {
		t.Fatal("accepted malformed JSON")
	}
	if err := os.WriteFile(path, []byte(`{"deviceId":"persisted"}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = ReadConfig(path)
	if err != nil || got.DeviceID != "persisted" || !got.SafeDelete || got.UploadConcurrency != 2 {
		t.Fatalf("read incomplete config = %+v, %v", got, err)
	}
}

func TestSyncConfigNormalizeAndPairs(t *testing.T) {
	root := t.TempDir()
	raw := root + "/old/../photos/"
	cfg := Config{UploadConcurrency: 10, ChunkSizeMB: 12, PollIntervalSec: 1,
		Proxy: ProxyConfig{Mode: "unknown", Address: " host:123 "},
		Pairs: []SyncPair{{LocalRoot: raw, Mode: "unknown"}},
	}
	cfg.Normalize()
	first := cfg.Pairs[0]
	if cfg.DeviceName == "" || cfg.DeviceID == "" || cfg.UploadConcurrency != 4 || cfg.ChunkSizeMB != 8 ||
		cfg.PollIntervalSec != 10 || cfg.Proxy != (ProxyConfig{Mode: ProxySystem, Address: "host:123"}) ||
		first.ID == "" || first.Mode != ModeMirror || first.LocalRoot != filepath.Join(root, "photos") {
		t.Fatalf("normalized = %+v", cfg)
	}
	cfg.UploadConcurrency, cfg.PollIntervalSec, cfg.ChunkSizeMB = -1, 8000, 16
	cfg.Normalize()
	if cfg.UploadConcurrency != 1 || cfg.PollIntervalSec != 3600 || cfg.ChunkSizeMB != 16 {
		t.Fatalf("normalized limits = %+v", cfg)
	}
	second := cfg.UpsertPair(SyncPair{LocalRoot: filepath.Join(root, "other"), Mode: ModeUploadOnly})
	if second.ID == "" || second.ID == first.ID || len(cfg.Pairs) != 2 {
		t.Fatalf("added pair = %+v, pairs = %+v", second, cfg.Pairs)
	}
	replaced := cfg.UpsertPair(SyncPair{LocalRoot: raw, Enabled: true, Mode: ModePullOnly})
	if replaced.ID != first.ID || !replaced.Enabled || len(cfg.Pairs) != 2 {
		t.Fatalf("replacement by path = %+v", replaced)
	}
	second.LocalRoot = filepath.Join(root, "renamed")
	cfg.UpsertPair(second)
	if found, ok := cfg.FindPairByLocal(second.LocalRoot + "/."); !ok || found != second {
		t.Fatalf("lookup = %+v, %v", found, ok)
	}
	if !cfg.RemovePair(first.ID) || cfg.RemovePair(first.ID) || len(cfg.Pairs) != 1 {
		t.Fatalf("remaining pairs = %+v", cfg.Pairs)
	}
}

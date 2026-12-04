package sync

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

func deviceName() string {
	name, _ := os.Hostname()
	if strings.TrimSpace(name) == "" {
		return "Lightdesk"
	}
	return name
}

func DefaultConfig() Config {
	return Config{
		DeviceID: uuid.NewString(), DeviceName: deviceName(), SafeDelete: true,
		Proxy: ProxyConfig{Mode: ProxySystem}, UploadConcurrency: 2, ChunkSizeMB: 8, PollIntervalSec: 30,
	}
}

func (c *Config) Normalize() {
	if strings.TrimSpace(c.DeviceID) == "" {
		c.DeviceID = uuid.NewString()
	}
	if strings.TrimSpace(c.DeviceName) == "" {
		c.DeviceName = deviceName()
	}
	c.UploadConcurrency = min(4, max(1, c.UploadConcurrency))
	if c.ChunkSizeMB != 16 {
		c.ChunkSizeMB = 8
	}
	c.PollIntervalSec = min(3600, max(10, c.PollIntervalSec))
	c.Proxy.Mode = c.Proxy.Mode.Normalize()
	c.Proxy.Address = strings.TrimSpace(c.Proxy.Address)
	for i := range c.Pairs {
		normalizePair(&c.Pairs[i])
		if c.Pairs[i].ID == "" {
			c.Pairs[i].ID = uuid.NewString()
		}
	}
}

func cleanLocalRoot(root string) string {
	if root == "" {
		return ""
	}
	return filepath.Clean(root)
}

func normalizePair(p *SyncPair) {
	p.LocalRoot = cleanLocalRoot(p.LocalRoot)
	p.Mode = p.Mode.Normalize()
}

func ReadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	cfg.Normalize()
	return cfg, nil
}

func WriteConfig(path string, cfg Config) error {
	cfg.Pairs = append([]SyncPair(nil), cfg.Pairs...)
	cfg.Normalize()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(append(data, '\n'))
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (c *Config) UpsertPair(p SyncPair) SyncPair {
	normalizePair(&p)
	for i, current := range c.Pairs {
		if p.ID != "" && p.ID == current.ID {
			c.Pairs[i] = p
			return p
		}
	}
	for i, current := range c.Pairs {
		if p.LocalRoot != "" && p.LocalRoot == cleanLocalRoot(current.LocalRoot) {
			if p.ID == "" {
				p.ID = current.ID
				if p.ID == "" {
					p.ID = uuid.NewString()
				}
			}
			c.Pairs[i] = p
			return p
		}
	}
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	c.Pairs = append(c.Pairs, p)
	return p
}

func (c *Config) RemovePair(pairID string) bool {
	for i, p := range c.Pairs {
		if p.ID == pairID {
			copy(c.Pairs[i:], c.Pairs[i+1:])
			c.Pairs[len(c.Pairs)-1] = SyncPair{}
			c.Pairs = c.Pairs[:len(c.Pairs)-1]
			return true
		}
	}
	return false
}

func (c *Config) FindPairByLocal(localRoot string) (SyncPair, bool) {
	root := cleanLocalRoot(localRoot)
	for _, p := range c.Pairs {
		if cleanLocalRoot(p.LocalRoot) == root {
			return p, true
		}
	}
	return SyncPair{}, false
}

package sync

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"lightdesk/internal/ui/usersettings"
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
	if err := usersettings.ReadJSON(path, &cfg); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return Config{}, err
	}
	cfg.Normalize()
	return cfg, nil
}

func WriteConfig(path string, cfg Config) error {
	cfg.Pairs = append([]SyncPair(nil), cfg.Pairs...)
	cfg.Normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return usersettings.WriteJSON(path, cfg, "  ")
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

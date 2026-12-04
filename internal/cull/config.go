package cull

import (
	"encoding/json"
	"errors"
	"os"
)

type Sensitivity string

const (
	SensitivityStrict   Sensitivity = "strict"
	SensitivityStandard Sensitivity = "standard"
	SensitivityLoose    Sensitivity = "loose"
	SensitivityCustom   Sensitivity = "custom"

	MinHamming = 1
	MaxHamming = 64
)

type Config struct {
	Sensitivity        Sensitivity `json:"sensitivity"`
	MaxHamming         int         `json:"maxHammingDistance,omitempty"`
	AutoRecommend      bool        `json:"autoRecommend"`
	DefaultCompareMode bool        `json:"defaultCompareMode"`
	SkipVideos         bool        `json:"skipVideos"`
}

func DefaultConfig() Config {
	return Config{
		Sensitivity:        SensitivityStandard,
		AutoRecommend:      true,
		DefaultCompareMode: true,
		SkipVideos:         true,
	}
}

func presetHamming(s Sensitivity) int {
	switch s {
	case SensitivityStrict:
		return 10
	case SensitivityLoose:
		return 22
	default:
		return 16
	}
}

func clampHamming(dist int) int {
	return min(MaxHamming, max(MinHamming, dist))
}

func (c *Config) Normalize() {
	switch c.Sensitivity {
	case SensitivityStrict, SensitivityStandard, SensitivityLoose, SensitivityCustom:
	default:
		c.Sensitivity = SensitivityStandard
	}
	if c.MaxHamming < 0 {
		c.MaxHamming = 0
	} else if c.MaxHamming > 0 {
		c.MaxHamming = clampHamming(c.MaxHamming)
	}
	if c.Sensitivity == SensitivityCustom && c.MaxHamming == 0 {
		c.Sensitivity = SensitivityStandard
	}
}

func (c Config) MaxHammingDistance() int {
	if c.MaxHamming > 0 {
		return clampHamming(c.MaxHamming)
	}
	return presetHamming(c.Sensitivity)
}

// ApplySensitivity applies a named preset and clears custom overrides.
func (c *Config) ApplySensitivity(s Sensitivity) {
	switch s {
	case SensitivityStrict, SensitivityStandard, SensitivityLoose:
		c.Sensitivity = s
	default:
		c.Sensitivity = SensitivityStandard
	}
	c.MaxHamming = 0
}

// SetMaxHammingDistance sets a custom max dHash Hamming distance and syncs the sensitivity state.
func (c *Config) SetMaxHammingDistance(dist int) {
	c.MaxHamming = clampHamming(dist)
	c.syncSensitivity()
}

func (c *Config) syncSensitivity() {
	dist := c.MaxHammingDistance()
	for _, s := range []Sensitivity{SensitivityStrict, SensitivityStandard, SensitivityLoose} {
		if dist == presetHamming(s) {
			c.Sensitivity = s
			c.MaxHamming = 0
			return
		}
	}
	c.Sensitivity = SensitivityCustom
}

func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), err
	}
	cfg.Normalize()
	return cfg, nil
}

func MarshalConfig(cfg Config) ([]byte, error) {
	cfg.Normalize()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

package search

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"lightdesk/internal/ui/usersettings"
)

type BackendMode string

const (
	ModeUnconfigured BackendMode = ""
	ModeLocal        BackendMode = "local"
	ModeRemote       BackendMode = "remote"
)

type AccelMode string

const (
	AccelAuto AccelMode = "auto"
	AccelGPU  AccelMode = "gpu"
	AccelCPU  AccelMode = "cpu"
)

type MirrorMode string

const (
	MirrorModelScope  MirrorMode = "modelscope"
	MirrorHuggingFace MirrorMode = "huggingface"
	MirrorHFMirror    MirrorMode = "hf-mirror"
	MirrorCustom      MirrorMode = "custom"
)

const (
	SlotEmbed    = "embed"
	SlotRerank   = "rerank"
	configSchema = 3
)

type LocalModelSpec struct {
	Filename  string `json:"filename,omitempty"`
	Projector string `json:"projector,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	Source    string `json:"source,omitempty"`
	Repo      string `json:"repo,omitempty"`
}

type LocalModelStatus struct {
	Ready                 bool
	Filename              string
	Projector             string
	SizeBytes             int64
	Missing               []string
	MissingRerankTemplate bool
}

// MissingProjector reports whether an otherwise ready local model has no paired mmproj vision projector.
func (s LocalModelStatus) MissingProjector() bool {
	return s.Ready && s.Projector == ""
}

// IncompatibleReranker reports whether a ready reranker GGUF lacks llama.cpp's tokenizer.chat_template.rerank metadata.
func (s LocalModelStatus) IncompatibleReranker() bool {
	return s.Ready && s.MissingRerankTemplate
}

// RemoteConfig describes an OpenAI / Ollama / llama-server compatible external service.
type RemoteConfig struct {
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key,omitempty"`
	EmbedModel    string `json:"embed_model"`
	Dimensions    int    `json:"dimensions,omitempty"`
	RerankEnabled bool   `json:"rerank_enabled,omitempty"`
	RerankURL     string `json:"rerank_url,omitempty"`
	RerankModel   string `json:"rerank_model,omitempty"`
}

// Config is persisted to search-config.json in the user settings directory.
type Config struct {
	Schema        int            `json:"schema"`
	Mode          BackendMode    `json:"mode"`
	Embed         LocalModelSpec `json:"embed"`
	RerankEnabled bool           `json:"rerank_enabled"`
	Rerank        LocalModelSpec `json:"rerank"`
	Accel         AccelMode      `json:"accel"`
	Mirror        MirrorMode     `json:"mirror"`
	CustomMirror  string         `json:"custom_mirror,omitempty"`
	HFToken       string         `json:"hf_token,omitempty"`
	Remote        RemoteConfig   `json:"remote"`
}

// DefaultConfig starts with empty local model slots.
func DefaultConfig() Config {
	return Config{
		Schema: configSchema,
		Accel:  AccelAuto,
		Mirror: MirrorModelScope,
		Remote: RemoteConfig{
			BaseURL:     "http://127.0.0.1:11434/v1",
			EmbedModel:  "qwen3-vl-embedding:2b",
			Dimensions:  Dimensions,
			RerankModel: "qwen3-vl-reranker:2b",
		},
	}
}

// Normalize fills in missing or invalid fields with safe defaults.
func (c *Config) Normalize() {
	def := DefaultConfig()
	c.Schema = configSchema
	switch c.Mode {
	case ModeUnconfigured, ModeLocal, ModeRemote:
	default:
		c.Mode = ModeUnconfigured
	}
	switch c.Accel {
	case AccelAuto, AccelGPU, AccelCPU:
	default:
		c.Accel = AccelAuto
	}
	switch c.Mirror {
	case MirrorModelScope, MirrorHuggingFace, MirrorHFMirror, MirrorCustom:
	default:
		c.Mirror = MirrorModelScope
	}
	c.CustomMirror = strings.TrimSpace(c.CustomMirror)
	c.HFToken = strings.TrimSpace(c.HFToken)
	c.Remote.BaseURL = strings.TrimSpace(c.Remote.BaseURL)
	c.Remote.EmbedModel = strings.TrimSpace(c.Remote.EmbedModel)
	c.Remote.RerankURL = strings.TrimSpace(c.Remote.RerankURL)
	c.Remote.RerankModel = strings.TrimSpace(c.Remote.RerankModel)
	if c.Remote.BaseURL == "" {
		c.Remote.BaseURL = def.Remote.BaseURL
	}
	if c.Remote.EmbedModel == "" {
		c.Remote.EmbedModel = def.Remote.EmbedModel
	}
	if c.Remote.Dimensions <= 0 {
		c.Remote.Dimensions = Dimensions
	}
	if c.Remote.RerankModel == "" {
		c.Remote.RerankModel = def.Remote.RerankModel
	}
}

// LoadConfig reads search-config.json. Schema 2 preset IDs and storage path overrides
// have no slot equivalent.
func LoadConfig(configPath string) (Config, error) {
	cfg := DefaultConfig()
	if configPath == "" {
		return cfg, nil
	}
	if err := usersettings.ReadJSON(configPath, &cfg); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return DefaultConfig(), err
	}
	if cfg.Schema < configSchema && cfg.Embed.Filename == "" {
		if cfg.Mode == ModeLocal {
			cfg.Mode = ModeUnconfigured
		}
		cfg.RerankEnabled = false
	}
	cfg.Normalize()
	return cfg, nil
}

// MarshalConfig encodes cfg as formatted JSON.
func MarshalConfig(cfg Config) ([]byte, error) {
	cfg.Schema = configSchema
	return usersettings.MarshalJSON(cfg, "  ")
}

// WriteConfig atomically replaces the persisted search settings.
func WriteConfig(path string, cfg Config) error {
	cfg.Schema = configSchema
	return usersettings.WriteJSON(path, cfg, "  ")
}

// DefaultModelsDir returns the default local model storage path inside the app data dir.
func DefaultModelsDir(userDataDir string) string {
	if userDataDir == "" {
		return ""
	}
	return filepath.Join(userDataDir, "models")
}

// DefaultRuntimeDir returns the managed runtime cache path inside the app cache dir.
func DefaultRuntimeDir(cacheDir string) string {
	if cacheDir == "" {
		return ""
	}
	return filepath.Join(cacheDir, "runtime")
}

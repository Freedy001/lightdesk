package search

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// RemoteProbeResult reports detected vector dimensions and round-trip latency from TestRemote.
type RemoteProbeResult struct {
	Dimensions int
	Latency    time.Duration
}

// RemoteBackend implements Backend against an OpenAI / Ollama / llama-server compatible HTTP API.
type RemoteBackend struct {
	cfg        RemoteConfig
	embedURL   string
	rerankURL  string
	version    string
	dims       atomic.Int32
	client     *http.Client
	embedSide  int
	rerankSide int
}

// NewRemoteBackend validates cfg and constructs a RemoteBackend.
func NewRemoteBackend(cfg RemoteConfig) (*RemoteBackend, error) {
	embedURL, err := resolveRemoteEndpoint(cfg.BaseURL, "/embeddings")
	if err != nil {
		return nil, fmt.Errorf("无效的服务地址：%w", err)
	}
	model := strings.TrimSpace(cfg.EmbedModel)
	if model == "" {
		return nil, errors.New("请输入 Embedding 模型名称")
	}
	var rerankURL string
	if cfg.RerankEnabled {
		raw := strings.TrimSpace(cfg.RerankURL)
		if raw == "" {
			rerankURL, err = resolveRemoteEndpoint(cfg.BaseURL, "/rerank")
		} else {
			rerankURL, err = resolveRemoteRerankURL(raw)
		}
		if err != nil {
			return nil, fmt.Errorf("无效的精排服务地址：%w", err)
		}
	}
	dims := cfg.Dimensions
	if dims <= 0 {
		dims = Dimensions
	}
	b := &RemoteBackend{
		cfg:        cfg,
		embedURL:   embedURL,
		rerankURL:  rerankURL,
		embedSide:  embeddingSide,
		rerankSide: rerankingSide,
		client:     &http.Client{Timeout: 45 * time.Second},
	}
	b.dims.Store(int32(dims))
	b.version = computeRemoteIndexVersion(embedURL, model, dims, b.embedSide)
	return b, nil
}

func computeRemoteIndexVersion(embedURL, model string, dims, side int) string {
	sig := fmt.Sprintf("remote|%s|%s|%d|srgb-jpeg90-upright-%d|v1",
		strings.ToLower(strings.TrimRight(embedURL, "/")), model, dims, side)
	sum := sha256.Sum256([]byte(sig))
	return hex.EncodeToString(sum[:])
}

func (b *RemoteBackend) IndexVersion() string { return b.version }
func (b *RemoteBackend) Dimensions() int      { return int(b.dims.Load()) }
func (b *RemoteBackend) EmbedSide() int       { return b.embedSide }
func (b *RemoteBackend) RerankSide() int      { return b.rerankSide }
func (b *RemoteBackend) SupportsRerank() bool { return b.cfg.RerankEnabled && b.rerankURL != "" }
func (b *RemoteBackend) Close()               { b.client.CloseIdleConnections() }

func (b *RemoteBackend) Embed(ctx context.Context, text string, jpeg []byte) ([]float32, error) {
	body := embeddingRequest(text, jpeg)
	body["model"] = b.cfg.EmbedModel
	var response struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := b.postJSON(ctx, b.embedURL, body, &response); err != nil {
		return nil, err
	}
	if len(response.Data) != 1 {
		return nil, errors.New("外部向量服务返回了意外的结果数量")
	}
	vec := response.Data[0].Embedding
	if len(vec) == 0 {
		return nil, errors.New("外部向量服务返回了空向量")
	}
	return vec, nil
}

func (b *RemoteBackend) Rerank(ctx context.Context, query string, images [][]byte) ([]float64, error) {
	if !b.SupportsRerank() {
		return nil, errors.New("未启用外部精排接口")
	}
	if len(images) == 0 || len(images) > rerankBatch {
		return nil, errors.New("精排批次大小无效")
	}
	docs := make([]map[string]string, 0, len(images))
	for _, jpeg := range images {
		docs = append(docs, map[string]string{"image": dataURI(jpeg)})
	}
	body := map[string]any{
		"query":     promptText(query),
		"documents": docs,
		"top_n":     len(docs),
	}
	if m := strings.TrimSpace(b.cfg.RerankModel); m != "" {
		body["model"] = m
	}
	var response struct {
		Results []rerankScore `json:"results"`
	}
	if err := b.postJSON(ctx, b.rerankURL, body, &response); err != nil {
		return nil, err
	}
	return orderScores(response.Results, len(images))
}

func (b *RemoteBackend) postJSON(ctx context.Context, endpoint string, payload, output any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(b.cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接外部服务：%w", err)
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 8<<20)
	if resp.StatusCode != http.StatusOK {
		var failure struct {
			Error struct{ Message string } `json:"error"`
		}
		raw, _ := io.ReadAll(limited)
		_ = json.Unmarshal(raw, &failure)
		msg := strings.TrimSpace(failure.Error.Message)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 160 {
				msg = msg[:160] + "…"
			}
		}
		return fmt.Errorf("外部服务 HTTP %d %s", resp.StatusCode, msg)
	}
	return json.NewDecoder(limited).Decode(output)
}

// TestRemote sends a lightweight text embedding probe to verify connectivity and detect vector dimensions.
func TestRemote(ctx context.Context, cfg RemoteConfig) (RemoteProbeResult, error) {
	return testRemoteWithClient(ctx, cfg, nil)
}

func testRemoteWithClient(ctx context.Context, cfg RemoteConfig, client *http.Client) (RemoteProbeResult, error) {
	backend, err := NewRemoteBackend(cfg)
	if err != nil {
		return RemoteProbeResult{}, err
	}
	if client != nil {
		backend.client = client
	}
	defer backend.Close()
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	start := time.Now()
	vec, err := backend.Embed(probeCtx, "photo", nil)
	if err != nil {
		return RemoteProbeResult{}, err
	}
	return RemoteProbeResult{
		Dimensions: len(vec),
		Latency:    time.Since(start),
	}, nil
}

// IsLocalNetworkURL reports whether rawURL targets localhost or a private RFC1918 / link-local IP.
func IsLocalNetworkURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func resolveRemoteEndpoint(baseURL, suffix string) (string, error) {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return "", errors.New("地址不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("需要以 http:// 或 https:// 开头的有效地址")
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(cleanPath, suffix) {
		u.Path = cleanPath
		return u.String(), nil
	}
	u.Path = cleanPath + suffix
	return u.String(), nil
}

func resolveRemoteRerankURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("需要以 http:// 或 https:// 开头的有效地址")
	}
	return u.String(), nil
}

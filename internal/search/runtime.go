package search

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lightdesk/internal/platform"
)

const (
	imageInstruction = "Represent the user's input."
	queryInstruction = "Retrieve photographs that match the visible subjects, attributes, actions and setting in the user's description."
	embedSuffix      = "<|im_end|>\n<|im_start|>assistant\n"
)

type runtimeConfig struct {
	ServerPath            string
	Accel                 AccelMode
	Dimensions            int
	EmbedSide             int
	RerankSide            int
	Embedding             modelFiles
	Reranker              *modelFiles
	RerankEnabled         bool
	RerankTemplateFile    string
	RerankMissingTemplate bool
}

type Runtime struct {
	cfg           runtimeConfig
	version       string
	lane          chan struct{}
	pressure      atomic.Int32
	manualIndexes atomic.Int32
	rerankOn      atomic.Bool
	client        *http.Client
	closed        bool
	embed         *modelProcess
	rerank        *modelProcess
	lastRerank    bool
	idle          *time.Timer
	idleUntil     time.Time
}

func computeIndexVersion(embedding modelFiles, dims, embedSide int) string {
	if dims <= 0 {
		dims = Dimensions
	}
	if embedSide <= 0 {
		embedSide = embeddingSide
	}
	// Version depends strictly on model weights and preprocessing—never on OS/runtime binary hashes—
	// so vectors and pure GGUF model directories stay portable across platforms and runtime updates.
	signature := fmt.Sprintf("%s|%s|%s|%s|last|l2|float32|%d|srgb-jpeg90-upright-%d|template-v1",
		embedding.Weights.SHA256, embedding.Projector.SHA256,
		imageInstruction, queryInstruction, dims, embedSide)
	sum := sha256.Sum256([]byte(signature))
	return hex.EncodeToString(sum[:])
}

func newRuntime(cfg runtimeConfig) *Runtime {
	if cfg.Dimensions <= 0 {
		cfg.Dimensions = Dimensions
	}
	if cfg.EmbedSide <= 0 {
		cfg.EmbedSide = embeddingSide
	}
	if cfg.RerankSide <= 0 {
		cfg.RerankSide = rerankingSide
	}
	if cfg.Accel == "" {
		cfg.Accel = AccelAuto
	}
	if cfg.Reranker != nil {
		cfg.RerankMissingTemplate = ggufMissingRerankTemplate(cfg.Reranker.Weights.Path)
	}
	rt := &Runtime{
		cfg:     cfg,
		version: computeIndexVersion(cfg.Embedding, cfg.Dimensions, cfg.EmbedSide),
		lane:    make(chan struct{}, 1),
		client: &http.Client{
			Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, IdleConnTimeout: 30 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	rt.rerankOn.Store(cfg.RerankEnabled && cfg.Reranker != nil)
	return rt
}

func (r *Runtime) IndexVersion() string { return r.version }
func (r *Runtime) Dimensions() int      { return r.cfg.Dimensions }
func (r *Runtime) EmbedSide() int       { return r.cfg.EmbedSide }
func (r *Runtime) RerankSide() int      { return r.cfg.RerankSide }
func (r *Runtime) SupportsRerank() bool { return r.rerankOn.Load() }

// RerankTimeout leaves the overall deadline to the caller. invoke bounds each batch.
func (r *Runtime) RerankTimeout() time.Duration { return 0 }

// ReconfigureRerank updates the optional reranker without replacing the embedding process or index.
func (r *Runtime) ReconfigureRerank(ctx context.Context, runtimeRoot, modelsDir string, enabled bool, spec LocalModelSpec) error {
	var files *modelFiles
	var templateFile string
	var missingTemplate bool
	if enabled {
		pair, err := verifyLocalModel(ctx, modelsDir, spec)
		if err != nil {
			return fmt.Errorf("加载精排模型失败：%w", err)
		}
		files = &pair
		missingTemplate = ggufMissingRerankTemplate(pair.Weights.Path)
		templateFile, err = ensureRerankTemplateFile(runtimeRoot)
		if err != nil {
			return fmt.Errorf("保存精排模板失败：%w", err)
		}
	}
	if err := take(ctx, r.lane); err != nil {
		return err
	}
	defer give(r.lane)
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.closed {
		return errors.New("本地推理运行时已关闭")
	}
	stopProcess(&r.rerank)
	r.cfg.Reranker, r.cfg.RerankEnabled, r.cfg.RerankTemplateFile, r.cfg.RerankMissingTemplate = files, enabled, templateFile, missingTemplate
	r.rerankOn.Store(enabled)
	return nil
}

func (r *Runtime) Embed(ctx context.Context, text string, jpeg []byte) ([]float32, error) {
	return r.embedding(ctx, text, jpeg, false)
}

func (r *Runtime) embedding(ctx context.Context, text string, jpeg []byte, manualIndex bool) ([]float32, error) {
	body := embeddingRequest(text, jpeg)
	var response struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := r.invoke(ctx, false, "/v1/embeddings", body, &response, manualIndex); err != nil {
		return nil, err
	}
	if len(response.Data) != 1 || response.Data[0].Index != 0 {
		return nil, errors.New("向量服务返回了意外的结果数量")
	}
	return response.Data[0].Embedding, nil
}

func embeddingRequest(text string, jpeg []byte) map[string]any {
	instruction := queryInstruction
	if len(jpeg) > 0 {
		instruction = imageInstruction
	}
	prefix := "<|im_start|>system\n" + instruction + "<|im_end|>\n<|im_start|>user\n"
	body := map[string]any{"encoding_format": "float"}
	if len(jpeg) == 0 {
		body["input"] = prefix + promptText(text) + embedSuffix
	} else {
		body["input"] = []map[string]any{{"content": []any{
			map[string]string{"type": "text", "text": prefix},
			map[string]any{"type": "image_url", "image_url": map[string]string{"url": dataURI(jpeg)}},
			map[string]string{"type": "text", "text": embedSuffix},
		}}}
	}
	return body
}

func (r *Runtime) Rerank(ctx context.Context, query string, images [][]byte) ([]float64, error) {
	if !r.SupportsRerank() {
		return nil, errors.New("当前未启用精排模型")
	}
	if len(images) == 0 || len(images) > rerankBatch {
		return nil, errors.New("精排批次大小无效")
	}
	docs := make([]map[string]string, 0, len(images))
	for _, jpeg := range images {
		docs = append(docs, map[string]string{"image": dataURI(jpeg)})
	}
	body := map[string]any{"query": promptText(query), "documents": docs, "top_n": len(docs)}
	var response struct {
		Results []rerankScore `json:"results"`
	}
	if err := r.invoke(ctx, true, "/v1/rerank", body, &response, false); err != nil {
		return nil, err
	}
	return orderScores(response.Results, len(images))
}

type rerankScore struct {
	Index *int     `json:"index"`
	Score *float64 `json:"relevance_score"`
}

func orderScores(results []rerankScore, count int) ([]float64, error) {
	if len(results) != count {
		return nil, errors.New("精排服务返回了意外的分数数量")
	}
	scores, seen := make([]float64, count), make([]bool, count)
	for _, result := range results {
		if result.Index == nil || result.Score == nil || *result.Index < 0 || *result.Index >= count || seen[*result.Index] {
			return nil, errors.New("精排服务返回了无效的候选索引")
		}
		seen[*result.Index], scores[*result.Index] = true, *result.Score
	}
	return scores, nil
}

func promptText(text string) string {
	return strings.NewReplacer("<|", "＜|", "<__media__", "＜__media__").Replace(text)
}

func dataURI(jpeg []byte) string {
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpeg)
}

func (r *Runtime) invoke(ctx context.Context, reranker bool, endpoint string, body, result any, manualIndex bool) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := take(ctx, r.lane); err != nil {
		return err
	}
	defer give(r.lane)
	if r.closed {
		return errors.New("模型包已关闭")
	}
	level := platform.MemoryPressure(r.pressure.Load())
	if level == platform.MemoryCritical && !manualIndex {
		return errors.New("系统内存不足，模型已暂停")
	}

	slot, other, files := &r.embed, &r.rerank, r.cfg.Embedding
	templateFile := ""
	if reranker {
		if !r.cfg.RerankEnabled || r.cfg.Reranker == nil {
			return errors.New("当前未启用精排模型")
		}
		if r.cfg.Reranker.Projector.Path == "" {
			return errors.New("精排模型缺少 mmproj 视觉投影文件，请在设置中重新下载含 mmproj 的模型或与主权重一并导入")
		}
		if r.cfg.RerankMissingTemplate {
			return errors.New("精排模型 GGUF 缺少 llama.cpp 精排模板（tokenizer.chat_template.rerank），请换用兼容多模态精排的仓库（如 gorse-io/Qwen3-VL-Reranker-2B-GGUF）")
		}
		slot, other, files = &r.rerank, &r.embed, *r.cfg.Reranker
		templateFile = r.cfg.RerankTemplateFile
	}
	if level != platform.MemoryNormal {
		stopProcess(other)
	}
	if *slot != nil && (*slot).finished() {
		*slot = nil
	}
	if *slot == nil {
		worker, err := startModelWithFallback(ctx, r.client, r.cfg.ServerPath, files, reranker, r.cfg.Accel, templateFile)
		if err != nil {
			return err
		}
		*slot = worker
	}
	r.lastRerank = reranker
	err := (*slot).request(ctx, r.client, endpoint, body, result)
	if ctx.Err() != nil {
		stopProcess(slot)
	} else if reranker {
		r.retainReranker()
	}
	return err
}

func (r *Runtime) retainReranker() {
	const interval = 60 * time.Second
	r.idleUntil = time.Now().Add(interval)
	if r.idle != nil {
		r.idle.Stop()
	}
	r.idle = time.AfterFunc(interval, func() {
		if take(context.Background(), r.lane) == nil {
			if !time.Now().Before(r.idleUntil) {
				stopProcess(&r.rerank)
			}
			give(r.lane)
		}
	})
}

// SetPressure changes residency immediately and returns work to trim idle processes.
func (r *Runtime) SetPressure(level platform.MemoryPressure) func(context.Context) {
	r.pressure.Store(int32(level))
	return r.trimForPressure
}

func (r *Runtime) beginManualIndex(ctx context.Context) func() {
	r.manualIndexes.Add(1)
	return func() {
		if r.manualIndexes.Add(-1) == 0 && platform.MemoryPressure(r.pressure.Load()) == platform.MemoryCritical {
			r.trimForPressure(context.WithoutCancel(ctx))
		}
	}
}

func (r *Runtime) trimForPressure(ctx context.Context) {
	if take(ctx, r.lane) != nil {
		return
	}
	defer give(r.lane)
	switch platform.MemoryPressure(r.pressure.Load()) {
	case platform.MemoryCritical:
		if r.manualIndexes.Load() == 0 {
			stopProcess(&r.embed)
		}
		stopProcess(&r.rerank)
	case platform.MemoryWarning:
		if r.lastRerank && r.manualIndexes.Load() == 0 {
			stopProcess(&r.embed)
		} else {
			stopProcess(&r.rerank)
		}
	}
}

func (r *Runtime) Close() {
	_ = take(context.Background(), r.lane)
	defer give(r.lane)
	r.closed = true
	if r.idle != nil {
		r.idle.Stop()
	}
	stopProcess(&r.embed)
	stopProcess(&r.rerank)
	r.client.CloseIdleConnections()
}

type modelProcess struct {
	cmd       *exec.Cmd
	addr, key string
	done      chan struct{}
	log       modelLog
}

func startModelWithFallback(ctx context.Context, client *http.Client, binary string, files modelFiles, reranker bool, accel AccelMode, templateFile string) (*modelProcess, error) {
	gpuLayers := "all"
	if accel == AccelCPU {
		gpuLayers = "0"
	}
	proc, err := startModel(ctx, client, binary, files, reranker, gpuLayers, templateFile)
	if err == nil || accel != AccelAuto || gpuLayers == "0" || ctx.Err() != nil {
		return proc, err
	}
	// Graceful cross-platform fallback: if GPU offload failed (low VRAM / driver issue), retry on CPU.
	return startModel(ctx, client, binary, files, reranker, "0", templateFile)
}

func startModel(ctx context.Context, client *http.Client, binary string, files modelFiles, reranker bool, gpuLayers, templateFile string) (*modelProcess, error) {
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("无法监听本机推理端口：%w", err)
	}
	port := strconv.Itoa(socket.Addr().(*net.TCPAddr).Port)
	if err := socket.Close(); err != nil {
		return nil, err
	}
	key := make([]byte, 24)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	p := &modelProcess{
		addr: "http://127.0.0.1:" + port, key: hex.EncodeToString(key), done: make(chan struct{}),
	}
	args := []string{
		"--host", "127.0.0.1", "--port", port, "--no-ui", "--offline", "--log-verbosity", "2",
		"--model", files.Weights.Path,
		"--ctx-size", "4096", "--parallel", "1", "--image-min-tokens", "4", "--gpu-layers", gpuLayers,
	}
	if files.Projector.Path != "" {
		args = append(args, "--mmproj", files.Projector.Path)
	}
	if reranker {
		args = append(args, "--reranking", "--pooling", "rank", "--image-max-tokens", "768")
		if templateFile != "" {
			args = append(args, "--chat-template-file", templateFile)
		}
	} else {
		args = append(args, "--embedding", "--pooling", "last", "--image-max-tokens", "256")
	}
	p.cmd = exec.Command(binary, args...)
	p.cmd.Dir = filepath.Dir(binary)
	p.cmd.Env = buildRuntimeEnv(filepath.Dir(binary), p.key)
	p.cmd.Stderr = &p.log
	if err := p.cmd.Start(); err != nil {
		return nil, fmt.Errorf("无法启动本地模型：%w", err)
	}
	go func() {
		_ = p.cmd.Wait()
		close(p.done)
	}()

	ticker := time.NewTicker(110 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-p.done:
			return nil, fmt.Errorf("本地模型启动失败：%s", p.log.message())
		case <-startup.Done():
			stopProcess(&p)
			return nil, fmt.Errorf("等待本地模型启动：%w", startup.Err())
		case <-ticker.C:
			check, done := context.WithTimeout(startup, time.Second)
			err := p.request(check, client, "/health", nil, nil)
			done()
			if err == nil {
				return p, nil
			}
		}
	}
}

func buildRuntimeEnv(binDir, apiKey string) []string {
	var env []string
	var libVar string
	switch runtime.GOOS {
	case "darwin":
		libVar = "DYLD_LIBRARY_PATH"
	case "linux":
		libVar = "LD_LIBRARY_PATH"
	case "windows":
		libVar = "PATH"
	}
	existingLib := ""
	for _, value := range os.Environ() {
		if strings.HasPrefix(value, "LLAMA_ARG_") || strings.HasPrefix(value, "LLAMA_API_KEY=") {
			continue
		}
		if libVar != "" && strings.HasPrefix(value, libVar+"=") {
			existingLib = strings.TrimPrefix(value, libVar+"=")
			continue
		}
		env = append(env, value)
	}
	if libVar != "" && binDir != "" {
		if existingLib != "" {
			env = append(env, libVar+"="+binDir+string(os.PathListSeparator)+existingLib)
		} else {
			env = append(env, libVar+"="+binDir)
		}
	}
	env = append(env, "LLAMA_API_KEY="+apiKey)
	return env
}

func (p *modelProcess) finished() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func stopProcess(slot **modelProcess) {
	if p := *slot; p != nil {
		if !p.finished() {
			_ = p.cmd.Process.Kill()
			<-p.done
		}
		*slot = nil
	}
}

func (p *modelProcess) request(ctx context.Context, client *http.Client, endpoint string, body, output any) error {
	method := http.MethodGet
	var input io.Reader
	if body != nil {
		method = http.MethodPost
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.addr+endpoint, input)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	limited := io.LimitReader(response.Body, 4<<20)
	if response.StatusCode != http.StatusOK {
		var failure struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.NewDecoder(limited).Decode(&failure)
		msgLower := strings.ToLower(failure.Error.Message)
		if strings.Contains(msgLower, "--mmproj") {
			return errors.New("本地模型缺少 mmproj 视觉投影文件，请在设置中重新下载含 mmproj 的模型或与主权重一并导入")
		}
		if strings.Contains(msgLower, "rerank chat template") {
			return errors.New("精排模型 GGUF 缺少 llama.cpp 精排模板（tokenizer.chat_template.rerank），请换用兼容多模态精排的仓库（如 gorse-io/Qwen3-VL-Reranker-2B-GGUF）")
		}
		return fmt.Errorf("本地模型 HTTP %d %s", response.StatusCode, failure.Error.Message)
	}
	if output == nil {
		_, err := io.Copy(io.Discard, limited)
		return err
	}
	return json.NewDecoder(limited).Decode(output)
}

type modelLog struct {
	mu   sync.Mutex
	last string
}

func (l *modelLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last += string(p)
	if len(l.last) > 4096 {
		l.last = l.last[len(l.last)-4096:]
	}
	return len(p), nil
}

func (l *modelLog) message() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	msg := strings.TrimSpace(l.last)
	if msg == "" {
		return "llama-server 已退出"
	}
	lines := strings.Split(msg, "\n")
	return strings.Join(lines[max(0, len(lines)-4):], "\n")
}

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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lightdesk/internal/server/platform"
)

const (
	imageInstruction = "Represent the user's input."
	queryInstruction = "Retrieve photographs that match the visible subjects, attributes, actions and setting in the user's description."
	embedSuffix      = "<|im_end|>\n<|im_start|>assistant\n"
)

type Runtime struct {
	pack       modelPack
	version    string
	lane       chan struct{}
	pressure   atomic.Int32
	client     *http.Client
	closed     bool
	embed      *modelProcess
	rerank     *modelProcess
	lastRerank bool
	idle       *time.Timer
	idleUntil  time.Time
}

func newRuntime(pack modelPack) *Runtime {
	signature := fmt.Sprintf("%s|%s|%s|%s|%s|%s|last|l2|float32|%d|srgb-jpeg90-upright-%d|template-v1",
		pack.LlamaCPP, pack.Server.SHA256, pack.Embedding.Weights.SHA256, pack.Embedding.Projector.SHA256,
		imageInstruction, queryInstruction, Dimensions, embeddingSide)
	for _, library := range pack.Libraries {
		signature += "|" + library.SHA256
	}
	sum := sha256.Sum256([]byte(signature))
	return &Runtime{
		pack: pack, version: hex.EncodeToString(sum[:]), lane: make(chan struct{}, 1),
		client: &http.Client{
			Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, IdleConnTimeout: 30 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (r *Runtime) IndexVersion() string { return r.version }

func (r *Runtime) Embed(ctx context.Context, text string, jpeg []byte) ([]float32, error) {
	body := embeddingRequest(text, jpeg)
	var response struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := r.invoke(ctx, false, "/v1/embeddings", body, &response); err != nil {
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
	if err := r.invoke(ctx, true, "/v1/rerank", body, &response); err != nil {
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

func (r *Runtime) invoke(ctx context.Context, reranker bool, endpoint string, body, result any) error {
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
	if level == platform.MemoryCritical {
		return errors.New("系统内存不足，模型已暂停")
	}

	slot, other, files := &r.embed, &r.rerank, r.pack.Embedding
	if reranker {
		slot, other, files = &r.rerank, &r.embed, r.pack.Reranker
	}
	if level == platform.MemoryWarning {
		stopProcess(other)
	}
	if *slot != nil && (*slot).finished() {
		*slot = nil
	}
	if *slot == nil {
		worker, err := startModel(ctx, r.client, r.pack.Server.Path, files, reranker)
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
	return func(ctx context.Context) {
		if take(ctx, r.lane) != nil {
			return
		}
		defer give(r.lane)
		switch platform.MemoryPressure(r.pressure.Load()) {
		case platform.MemoryCritical:
			stopProcess(&r.embed)
			stopProcess(&r.rerank)
		case platform.MemoryWarning:
			if r.lastRerank {
				stopProcess(&r.embed)
			} else {
				stopProcess(&r.rerank)
			}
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

func startModel(ctx context.Context, client *http.Client, binary string, files modelFiles, reranker bool) (*modelProcess, error) {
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
		"--model", files.Weights.Path, "--mmproj", files.Projector.Path,
		"--ctx-size", "4096", "--parallel", "1", "--image-min-tokens", "4", "--gpu-layers", "all",
	}
	if reranker {
		args = append(args, "--reranking", "--pooling", "rank", "--image-max-tokens", "768")
	} else {
		args = append(args, "--embedding", "--pooling", "last", "--image-max-tokens", "256")
	}
	p.cmd = exec.Command(binary, args...)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "LLAMA_ARG_") && !strings.HasPrefix(value, "LLAMA_API_KEY=") {
			p.cmd.Env = append(p.cmd.Env, value)
		}
	}
	p.cmd.Env = append(p.cmd.Env, "LLAMA_API_KEY="+p.key)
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

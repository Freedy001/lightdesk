package search

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const llamaVersion = "v1.1.0"

// DefaultRerankTemplate is written to a runtime-managed template file for standard GGUF rerankers
// so end users never need Python tools to rewrite GGUF metadata.
const DefaultRerankTemplate = `<|im_start|>system
Judge whether the Document meets the requirements based on the Query and the Instruct provided. Note that the answer can only be "yes" or "no".<|im_end|>
<|im_start|>user
<Instruct>: Decide whether the photograph matches the visible subjects, attributes, actions and setting in the description.
<Query>: {{ query }}
<Document>: {{ document }}<|im_end|>
<|im_start|>assistant
<think>

</think>

`

type artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type modelFiles struct {
	Weights   artifact `json:"weights"`
	Projector artifact `json:"projector"`
}

type modelPack struct {
	Schema     int         `json:"schema"`
	LlamaCPP   string      `json:"llama_cpp,omitempty"`
	Dimensions int         `json:"dimensions,omitempty"`
	EmbedSide  int         `json:"embed_side,omitempty"`
	RerankSide int         `json:"rerank_side,omitempty"`
	Server     *artifact   `json:"server,omitempty"`
	Libraries  []artifact  `json:"libraries,omitempty"`
	Embedding  modelFiles  `json:"embedding"`
	Reranker   *modelFiles `json:"reranker,omitempty"`
}

// FindInstalledRuntime checks dir for a usable llama-server binary.
func FindInstalledRuntime(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	candidate := filepath.Join(dir, ServerBinaryName())
	if isExecutableFile(candidate) {
		return candidate, true
	}
	return "", false
}

// ResolveRuntimeBinary locates a llama-server executable across managed runtime cache, env override, and PATH.
func ResolveRuntimeBinary(runtimeRoot string, accel AccelMode) (string, bool) {
	if envBin := strings.TrimSpace(os.Getenv("LIGHTDESK_LLAMA_SERVER")); envBin != "" {
		if isExecutableFile(envBin) {
			return envBin, true
		}
	}
	target := RuntimeTarget(accel)
	candidates := []string{
		filepath.Join(runtimeRoot, RuntimeReleaseTag, target),
		filepath.Join(runtimeRoot, RuntimeReleaseTag, runtimeTargetKey("cpu")),
		runtimeRoot,
	}
	for _, dir := range candidates {
		if bin, ok := FindInstalledRuntime(dir); ok {
			return bin, true
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		for _, dir := range []string{
			filepath.Join(exeDir, "runtime"),
			filepath.Join(exeDir, "..", "Resources", "runtime"),
		} {
			if bin, ok := FindInstalledRuntime(dir); ok {
				return bin, true
			}
		}
	}
	if found, err := exec.LookPath(ServerBinaryName()); err == nil && isExecutableFile(found) {
		return found, true
	}
	return "", false
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.HasSuffix(strings.ToLower(path), ".exe")
	}
	return info.Mode().Perm()&0111 != 0
}

// LoadLocalRuntime loads verified managed models with the platform's llama-server.
func LoadLocalRuntime(ctx context.Context, runtimeRoot, modelsDir string, cfg Config) (*Runtime, error) {
	embed, err := verifyLocalModel(ctx, modelsDir, cfg.Embed)
	if err != nil {
		return nil, fmt.Errorf("加载召回模型失败：%w", err)
	}
	serverPath, ok := ResolveRuntimeBinary(runtimeRoot, cfg.Accel)
	if !ok {
		return nil, errors.New("尚未安装本地推理运行时（llama-server）")
	}
	rt := newRuntime(runtimeConfig{
		ServerPath: serverPath,
		Accel:      cfg.Accel,
		Embedding:  embed,
		Dimensions: localEmbeddingDimensions(embed.Weights.Path),
	})
	if cfg.RerankEnabled {
		if err := rt.ReconfigureRerank(ctx, runtimeRoot, modelsDir, true, cfg.Rerank); err != nil {
			rt.Close()
			return nil, err
		}
	}
	return rt, nil
}

type ggufMetadata struct {
	valid               bool
	architecture        string
	embeddingDimensions int
	hasRerankTemplate   bool
}

type cachedGGUFMetadata struct {
	size    int64
	modTime int64
	meta    ggufMetadata
}

var (
	ggufMetaMu    sync.Mutex
	ggufMetaCache = make(map[string]cachedGGUFMetadata)
)

func localEmbeddingDimensions(file string) int {
	if meta := inspectGGUFMetadata(file); meta.embeddingDimensions > 0 {
		return meta.embeddingDimensions
	}
	return Dimensions
}

func ggufMissingRerankTemplate(file string) bool {
	meta := inspectGGUFMetadata(file)
	return meta.valid && !meta.hasRerankTemplate
}

func inspectGGUFMetadata(file string) ggufMetadata {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return ggufMetadata{}
	}
	ggufMetaMu.Lock()
	if cached, ok := ggufMetaCache[file]; ok && cached.size == info.Size() && cached.modTime == info.ModTime().UnixNano() {
		ggufMetaMu.Unlock()
		return cached.meta
	}
	ggufMetaMu.Unlock()

	meta := readGGUFMetadata(file)
	ggufMetaMu.Lock()
	if len(ggufMetaCache) > 64 {
		clear(ggufMetaCache)
	}
	ggufMetaCache[file] = cachedGGUFMetadata{
		size:    info.Size(),
		modTime: info.ModTime().UnixNano(),
		meta:    meta,
	}
	ggufMetaMu.Unlock()
	return meta
}

func readGGUFMetadata(file string) ggufMetadata {
	f, err := os.Open(file)
	if err != nil {
		return ggufMetadata{}
	}
	defer f.Close()
	// Metadata comes before tensor data. Limit work on files without usable metadata.
	r := bufio.NewReader(io.LimitReader(f, 64<<20))
	var header [24]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || string(header[:4]) != "GGUF" {
		return ggufMetadata{}
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch order.Uint32(header[4:8]) {
	case 2, 3:
	default:
		order = binary.BigEndian
		if order.Uint32(header[4:8]) != 3 {
			return ggufMetadata{}
		}
	}

	kvCount := order.Uint64(header[16:24])
	if kvCount > 1<<16 {
		return ggufMetadata{}
	}
	var meta ggufMetadata
	lengths := make(map[string]uint32)
	complete := true
	for range kvCount {
		key, err := readGGUFMetadataString(r, order, 1024)
		if err != nil {
			complete = false
			break
		}
		var kind uint32
		if binary.Read(r, order, &kind) != nil {
			complete = false
			break
		}
		switch {
		case key == "general.architecture" && kind == 8:
			meta.architecture, err = readGGUFMetadataString(r, order, 1024)
		case key == "tokenizer.chat_template.rerank" && kind == 8:
			var tmpl string
			tmpl, err = readGGUFMetadataString(r, order, 1<<20)
			if err == nil && strings.TrimSpace(tmpl) != "" {
				meta.hasRerankTemplate = true
			}
		case kind == 4 && (strings.HasSuffix(key, ".embedding_length") || strings.HasSuffix(key, ".embedding_length_out")):
			var length uint32
			if err = binary.Read(r, order, &length); err == nil && length > 0 && length <= 1<<16 {
				lengths[key] = length
			}
		default:
			err = skipGGUFMetadataValue(r, order, kind)
		}
		if err != nil {
			complete = false
			break
		}
	}
	meta.valid = complete
	if meta.architecture != "" {
		if out := lengths[meta.architecture+".embedding_length_out"]; out > 0 {
			meta.embeddingDimensions = int(out)
		} else if length := lengths[meta.architecture+".embedding_length"]; length > 0 {
			meta.embeddingDimensions = int(length)
		}
	}
	return meta
}

func readGGUFMetadataString(r io.Reader, order binary.ByteOrder, maxLen uint64) (string, error) {
	var length uint64
	if err := binary.Read(r, order, &length); err != nil {
		return "", err
	}
	if length > maxLen {
		return "", errors.New("GGUF 元数据字符串过长")
	}
	value := make([]byte, int(length))
	_, err := io.ReadFull(r, value)
	return string(value), err
}

func skipGGUFMetadataValue(r *bufio.Reader, order binary.ByteOrder, kind uint32) error {
	// Scalar widths for GGUF metadata value types. Strings and arrays are length-prefixed.
	width := [...]uint64{1, 1, 2, 2, 4, 4, 4, 1, 0, 0, 8, 8, 8}
	count := uint64(1)
	if kind == 9 {
		if err := binary.Read(r, order, &kind); err != nil {
			return err
		}
		if err := binary.Read(r, order, &count); err != nil {
			return err
		}
	}
	if kind >= uint32(len(width)) || kind == 9 || count > 1<<20 {
		return errors.New("GGUF 元数据类型或数组长度无效")
	}
	if kind != 8 {
		_, err := r.Discard(int(count * width[kind]))
		return err
	}
	for range count {
		var length uint64
		if err := binary.Read(r, order, &length); err != nil {
			return err
		}
		if length > 32<<20 {
			return errors.New("GGUF 元数据字符串过长")
		}
		if _, err := r.Discard(int(length)); err != nil {
			return err
		}
	}
	return nil
}

// LoadRuntime verifies a local model pack directory (schema v1 self-contained or schema v2 pure models).
func LoadRuntime(ctx context.Context, dir string) (*Runtime, error) {
	return loadPackWithFallback(ctx, dir, "", AccelAuto)
}

func loadPackWithFallback(ctx context.Context, dir, runtimeRoot string, accel AccelMode) (*Runtime, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(filepath.Join(root, "lightdesk-models.json"))
	if err != nil {
		return nil, fmt.Errorf("无法打开模型包清单：%w", err)
	}
	defer file.Close()
	var pack modelPack
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&pack); err != nil {
		return nil, fmt.Errorf("无法读取模型包清单：%w", err)
	}
	if pack.Schema != 1 && pack.Schema != 2 {
		return nil, fmt.Errorf("不支持的模型包格式版本：%d", pack.Schema)
	}
	if pack.Schema == 1 && pack.LlamaCPP != llamaVersion {
		return nil, fmt.Errorf("需要 Lightdesk 格式的 %s 模型包", llamaVersion)
	}

	receipts := readVerifiedReceipts(root)
	verify := func(asset *artifact) error {
		return verifyArtifactFast(ctx, root, asset, receipts)
	}
	if err := verify(&pack.Embedding.Weights); err != nil {
		return nil, fmt.Errorf("校验 %s：%w", pack.Embedding.Weights.Path, err)
	}
	if err := verify(&pack.Embedding.Projector); err != nil {
		return nil, fmt.Errorf("校验 %s：%w", pack.Embedding.Projector.Path, err)
	}
	if pack.Reranker != nil {
		if err := verify(&pack.Reranker.Weights); err != nil {
			return nil, fmt.Errorf("校验 %s：%w", pack.Reranker.Weights.Path, err)
		}
		if err := verify(&pack.Reranker.Projector); err != nil {
			return nil, fmt.Errorf("校验 %s：%w", pack.Reranker.Projector.Path, err)
		}
	}

	var serverPath string
	if pack.Server != nil && pack.Server.Path != "" {
		if err := verify(pack.Server); err != nil {
			return nil, fmt.Errorf("校验 %s：%w", pack.Server.Path, err)
		}
		for i := range pack.Libraries {
			if err := verify(&pack.Libraries[i]); err != nil {
				return nil, fmt.Errorf("校验 %s：%w", pack.Libraries[i].Path, err)
			}
		}
		if !isExecutableFile(pack.Server.Path) {
			return nil, errors.New("模型包中的 llama-server 无法执行")
		}
		serverPath = pack.Server.Path
	} else {
		resolved, ok := ResolveRuntimeBinary(runtimeRoot, accel)
		if !ok {
			return nil, errors.New("该模型包不包含运行时，请先下载或安装对应平台的 llama-server")
		}
		serverPath = resolved
	}

	var rerankTemplate string
	if pack.Schema == 2 && pack.Reranker != nil && runtimeRoot != "" {
		rerankTemplate, _ = ensureRerankTemplateFile(runtimeRoot)
	}
	return newRuntime(runtimeConfig{
		ServerPath:         serverPath,
		Accel:              accel,
		Dimensions:         pack.Dimensions,
		EmbedSide:          pack.EmbedSide,
		RerankSide:         pack.RerankSide,
		Embedding:          pack.Embedding,
		Reranker:           pack.Reranker,
		RerankEnabled:      pack.Reranker != nil,
		RerankTemplateFile: rerankTemplate,
	}), nil
}

func verifyLocalModel(ctx context.Context, modelsDir string, spec LocalModelSpec) (modelFiles, error) {
	if err := ctx.Err(); err != nil {
		return modelFiles{}, err
	}
	receipts := readVerifiedReceipts(modelsDir)
	verify := func(name string) (artifact, error) {
		info, err := statModelFile(modelsDir, name)
		if err != nil {
			return artifact{}, fmt.Errorf("无法读取模型文件 %q：%w", name, err)
		}
		full, err := filepath.Abs(filepath.Join(modelsDir, name))
		if err != nil {
			return artifact{}, err
		}
		rec := receipts[name]
		if rec.Size != info.Size() || rec.ModTime != info.ModTime().UnixNano() || len(rec.SHA256) != 64 {
			sha, err := hashFileSHA256(ctx, full)
			if err != nil {
				return artifact{}, err
			}
			rec = verifiedReceipt{Size: info.Size(), ModTime: info.ModTime().UnixNano(), SHA256: sha}
			saveVerifiedReceipt(modelsDir, name, rec)
		}
		return artifact{Path: full, SHA256: rec.SHA256}, nil
	}

	weights, err := verify(spec.Filename)
	if err != nil {
		return modelFiles{}, err
	}
	files := modelFiles{Weights: weights}
	if spec.Projector != "" {
		files.Projector, err = verify(spec.Projector)
	}
	return files, err
}

// verifyArtifactFast checks verified receipts (size + mtime) before hashing multi-GB artifacts on startup.
func verifyArtifactFast(ctx context.Context, root string, entry *artifact, receipts map[string]verifiedReceipt) error {
	if !filepath.IsLocal(entry.Path) || len(entry.SHA256) != 64 {
		return errors.New("模型包清单中的路径或 SHA-256 无效")
	}
	path, err := filepath.EvalSymlinks(filepath.Join(root, entry.Path))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("模型文件必须位于模型包内")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("模型文件必须是普通文件")
	}
	key := filepath.ToSlash(rel)
	if rec, ok := receipts[key]; ok && rec.Size == info.Size() && rec.ModTime == info.ModTime().UnixNano() && strings.EqualFold(rec.SHA256, entry.SHA256) {
		entry.Path, entry.SHA256 = path, rec.SHA256
		return nil
	}
	actual, err := hashFileSHA256(ctx, path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(actual, entry.SHA256) {
		return errors.New("SHA-256 校验失败")
	}
	saveVerifiedReceipt(root, key, verifiedReceipt{
		Size:    info.Size(),
		ModTime: info.ModTime().UnixNano(),
		SHA256:  actual,
	})
	entry.Path, entry.SHA256 = path, actual
	return nil
}

func ensureRerankTemplateFile(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "rerank-template.jinja")
	if data, err := os.ReadFile(path); err == nil && string(data) == DefaultRerankTemplate {
		return path, nil
	}
	if err := os.WriteFile(path, []byte(DefaultRerankTemplate), 0644); err != nil {
		return "", err
	}
	return path, nil
}

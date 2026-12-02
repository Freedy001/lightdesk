package search

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DownloadProgress reports real-time download, verification, or extraction progress.
type DownloadProgress struct {
	AssetID    string
	File       string
	BytesDone  int64
	BytesTotal int64
	SpeedBPS   float64
	Stage      string // "downloading", "verifying", "extracting", "done"
}

type verifiedReceipt struct {
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	SHA256  string `json:"sha256"`
}

var (
	receiptMu            sync.Mutex
	modelFilesMu         sync.Mutex
	activeModelDownloads sync.Map
)

func readVerifiedReceipts(dir string) map[string]verifiedReceipt {
	data, err := os.ReadFile(filepath.Join(dir, ".lightdesk-verified.json"))
	if err != nil {
		return make(map[string]verifiedReceipt)
	}
	var out map[string]verifiedReceipt
	if json.Unmarshal(data, &out) != nil || out == nil {
		return make(map[string]verifiedReceipt)
	}
	return out
}

func saveVerifiedReceipt(dir, filename string, receipt verifiedReceipt) {
	_ = updateVerifiedReceipts(dir, map[string]verifiedReceipt{filename: receipt}, nil)
}

func updateVerifiedReceipts(dir string, added map[string]verifiedReceipt, removed []string) error {
	receiptMu.Lock()
	defer receiptMu.Unlock()
	receipts := readVerifiedReceipts(dir)
	for _, name := range removed {
		delete(receipts, name)
	}
	for name, receipt := range added {
		receipts[name] = receipt
	}
	data, err := json.MarshalIndent(receipts, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".lightdesk-verified-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, ".lightdesk-verified.json"))
}

func validSlot(slot string) bool { return slot == SlotEmbed || slot == SlotRerank }

func modelFilename(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return (ext == ".gguf" || ext == ".bin") && filepath.IsLocal(name) &&
		filepath.Base(name) == name && !strings.ContainsAny(name, `\/:<>"|?*`)
}

func nameTokens(name string) []string {
	stem := strings.ToLower(strings.TrimSuffix(path.Base(name), path.Ext(name)))
	return strings.FieldsFunc(stem, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' '
	})
}

func projectorFilename(name string) bool {
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, ".gguf") {
		return false
	}
	stem := strings.TrimSuffix(lower, ".gguf")
	return strings.HasPrefix(stem, "mmproj") || slices.Contains(nameTokens(name), "mmproj")
}

func statModelFile(dir, name string) (os.FileInfo, error) {
	if dir == "" || !modelFilename(name) {
		return nil, errors.New("无效的托管模型文件名")
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("模型文件必须是非空普通文件")
	}
	return info, nil
}

func InspectLocalModel(modelsDir string, spec LocalModelSpec) LocalModelStatus {
	status := LocalModelStatus{Filename: spec.Filename, Projector: spec.Projector}
	if spec.Filename == "" {
		return status
	}
	modelFilesMu.Lock()
	defer modelFilesMu.Unlock()
	for _, name := range []string{spec.Filename, spec.Projector} {
		if name != "" {
			if info, err := statModelFile(modelsDir, name); err == nil {
				status.SizeBytes += info.Size()
			} else {
				status.Missing = append(status.Missing, name)
			}
		}
	}
	status.Ready = len(status.Missing) == 0
	return status
}

// InspectLocalSlot checks managed files for slot and validates GGUF reranker template metadata when inspecting SlotRerank.
func InspectLocalSlot(modelsDir, slot string, spec LocalModelSpec) LocalModelStatus {
	status := InspectLocalModel(modelsDir, spec)
	if slot == SlotRerank && status.Ready {
		status.MissingRerankTemplate = ggufMissingRerankTemplate(filepath.Join(modelsDir, spec.Filename))
	}
	return status
}

// RemoveLocalModel removes a slot's files except those still referenced by another slot.
func RemoveLocalModel(modelsDir string, spec LocalModelSpec, keepFiles ...string) error {
	modelFilesMu.Lock()
	defer modelFilesMu.Unlock()
	var removed []string
	var removeErr error
	for _, name := range []string{spec.Filename, spec.Projector} {
		if name == "" || slices.Contains(keepFiles, name) {
			continue
		}
		if modelsDir == "" || !modelFilename(name) {
			removeErr = errors.Join(removeErr, fmt.Errorf("无效的托管模型文件名：%q", name))
			continue
		}
		fullPath := filepath.Join(modelsDir, name)
		info, err := os.Lstat(fullPath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			removeErr = errors.Join(removeErr, err)
			continue
		}
		if info.IsDir() {
			removeErr = errors.Join(removeErr, fmt.Errorf("模型文件是目录：%q", name))
			continue
		}
		shared := slices.ContainsFunc(keepFiles, func(keep string) bool {
			if !modelFilename(keep) || !strings.EqualFold(keep, name) {
				return false
			}
			other, err := os.Lstat(filepath.Join(modelsDir, keep))
			return err == nil && os.SameFile(info, other)
		})
		if shared {
			continue
		}
		if err := os.Remove(fullPath); err != nil {
			removeErr = errors.Join(removeErr, err)
		} else {
			removed = append(removed, name)
		}
	}
	if len(removed) > 0 {
		removeErr = errors.Join(removeErr, updateVerifiedReceipts(modelsDir, nil, removed))
	}
	return removeErr
}

type stagedModelFile struct {
	file string
	sha  string
}

// ImportLocalModel copies a main weight and its optional projector into managed storage.
func ImportLocalModel(ctx context.Context, modelsDir, slot string, paths []string) (LocalModelSpec, error) {
	if modelsDir == "" || !validSlot(slot) {
		return LocalModelSpec{}, errors.New("无效的模型存储目录或槽位")
	}
	var weights, projector string
	for _, file := range paths {
		name := filepath.Base(file)
		if !modelFilename(name) {
			return LocalModelSpec{}, fmt.Errorf("仅支持 .gguf 或 .bin 模型文件：%s", name)
		}
		target := &weights
		if projectorFilename(name) {
			target = &projector
		}
		if *target != "" && *target != file {
			return LocalModelSpec{}, errors.New("请选择一个主权重和至多一个 mmproj 视觉投影文件")
		}
		*target = file
	}
	if weights == "" {
		if projector != "" {
			return LocalModelSpec{}, errors.New("仅选择了 mmproj 视觉投影文件，请同时选择模型主权重 .gguf 文件")
		}
		return LocalModelSpec{}, errors.New("请选择模型主权重文件")
	}
	if projector == "" && len(paths) == 1 {
		dir := filepath.Dir(weights)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return LocalModelSpec{}, err
		}
		var candidates []string
		for _, entry := range entries {
			if modelFilename(entry.Name()) && projectorFilename(entry.Name()) && entry.Type().IsRegular() {
				candidates = append(candidates, entry.Name())
			}
		}
		if name := selectProjector(filepath.Base(weights), candidates); name != "" {
			projector = filepath.Join(dir, name)
		}
	}
	if err := os.MkdirAll(modelsDir, 0700); err != nil {
		return LocalModelSpec{}, err
	}
	stage, err := os.MkdirTemp(modelsDir, ".import-*")
	if err != nil {
		return LocalModelSpec{}, err
	}
	defer os.RemoveAll(stage)
	var files []stagedModelFile
	for _, source := range []string{weights, projector} {
		if source == "" {
			continue
		}
		dest := filepath.Join(stage, filepath.Base(source))
		sha, err := copyModelFile(ctx, source, dest)
		if err != nil {
			return LocalModelSpec{}, err
		}
		files = append(files, stagedModelFile{file: dest, sha: sha})
	}
	return publishLocalModel(ctx, modelsDir, "local", "", files)
}

func copyModelFile(ctx context.Context, source, dest string) (string, error) {
	info, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", fmt.Errorf("模型文件必须是非空普通文件：%s", source)
	}
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	count, copyErr := copyWithContext(ctx, io.MultiWriter(out, hash), in)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return "", err
	}
	if count != info.Size() {
		return "", fmt.Errorf("复制期间模型文件大小发生变化：%s", source)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// publishLocalModel commits a complete selection and keeps existing slots intact on filename collisions.
func publishLocalModel(ctx context.Context, dir, source, repo string, files []stagedModelFile) (LocalModelSpec, error) {
	modelFilesMu.Lock()
	defer modelFilesMu.Unlock()
	if err := ctx.Err(); err != nil {
		return LocalModelSpec{}, err
	}
	spec := LocalModelSpec{Source: source, Repo: repo}
	receipts := readVerifiedReceipts(dir)
	added := make(map[string]verifiedReceipt, len(files))
	var created []string
	committed := false
	defer func() {
		if !committed {
			for _, name := range created {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}()

	for i, file := range files {
		info, err := os.Stat(file.file)
		if err != nil {
			return LocalModelSpec{}, err
		}
		base := filepath.Base(file.file)
		ext := filepath.Ext(base)
		name := base
		for suffix := 2; ; suffix++ {
			dest := filepath.Join(dir, name)
			existing, err := os.Lstat(dest)
			if errors.Is(err, os.ErrNotExist) {
				if err := os.Rename(file.file, dest); err != nil {
					return LocalModelSpec{}, err
				}
				created = append(created, name)
				added[name] = verifiedReceipt{Size: info.Size(), ModTime: info.ModTime().UnixNano(), SHA256: file.sha}
				break
			}
			if err != nil {
				return LocalModelSpec{}, err
			}
			rec := receipts[name]
			if existing.Mode().IsRegular() && existing.Size() == info.Size() &&
				rec.Size == existing.Size() && rec.ModTime == existing.ModTime().UnixNano() && rec.SHA256 == file.sha {
				break
			}
			name = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(base, ext), suffix, ext)
		}
		if i == 0 {
			spec.Filename = name
		} else {
			spec.Projector = name
		}
		spec.SizeBytes += info.Size()
	}
	if len(added) > 0 {
		if err := updateVerifiedReceipts(dir, added, nil); err != nil {
			return LocalModelSpec{}, err
		}
	}
	committed = true
	return spec, nil
}

const HFTokenRequiredMessage = "使用 Hugging Face 下载模型前，请先填写有效的 Access Token"

var ErrHFAccess = errors.New("Hugging Face 拒绝访问，请检查 Access Token 和仓库读取权限")

type downloadHTTPStatus int

func (s downloadHTTPStatus) Error() string { return fmt.Sprintf("下载服务返回 HTTP %d", int(s)) }

func isHFAuthError(mirror MirrorMode, err error) bool {
	var status downloadHTTPStatus
	return mirror == MirrorHuggingFace && errors.As(err, &status) &&
		(status == http.StatusUnauthorized || status == http.StatusForbidden)
}

func modelDownloadError(mirror MirrorMode, err error) error {
	var status downloadHTTPStatus
	if isHFAuthError(mirror, err) && errors.As(err, &status) {
		return fmt.Errorf("%w（HTTP %d）", ErrHFAccess, status)
	}
	return err
}

type repoModelFile struct {
	name, sha string
	size      int64
}

type modelDownload struct {
	repoModelFile
	url string
}

func DownloadCustomModel(ctx context.Context, client *http.Client, modelsDir, slot, modelInput string, mirror MirrorMode, customMirror, hfToken string, report func(DownloadProgress)) (LocalModelSpec, error) {
	input, token := strings.TrimSpace(modelInput), strings.TrimSpace(hfToken)
	if input == "" {
		return LocalModelSpec{}, errors.New("请输入模型仓库、文件路径或下载直链")
	}
	if mirror == MirrorHuggingFace && token == "" {
		return LocalModelSpec{}, errors.New(HFTokenRequiredMessage)
	}
	if modelsDir == "" || !validSlot(slot) {
		return LocalModelSpec{}, errors.New("无效的模型存储目录或槽位")
	}
	if client == nil {
		client = http.DefaultClient
	}

	files, source, repo, err := resolveModelDownloads(ctx, client, input, mirror, customMirror, token)
	if err != nil {
		return LocalModelSpec{}, modelDownloadError(mirror, err)
	}
	key := sha256.New()
	fmt.Fprintln(key, slot)
	for _, file := range files {
		fmt.Fprintln(key, file.url, file.sha, file.size)
	}
	stage, err := filepath.Abs(filepath.Join(modelsDir, ".lightdesk-downloads", hex.EncodeToString(key.Sum(nil))))
	if err != nil {
		return LocalModelSpec{}, err
	}
	if _, active := activeModelDownloads.LoadOrStore(stage, struct{}{}); active {
		return LocalModelSpec{}, errors.New("该模型正在下载")
	}
	defer activeModelDownloads.Delete(stage)
	if err := os.MkdirAll(stage, 0700); err != nil {
		return LocalModelSpec{}, err
	}
	var staged []stagedModelFile
	var done, remaining int64
	for _, file := range files {
		remaining += file.size
	}
	for i, file := range files {
		// Each file has an isolated partial, including repos with duplicate basenames.
		dest := filepath.Join(stage, strconv.Itoa(i), path.Base(file.name))
		remaining -= file.size
		onProgress := func(p DownloadProgress) {
			if report != nil {
				p.AssetID, p.File = slot, path.Base(file.name)
				p.BytesTotal = done + remaining + max(p.BytesTotal, p.BytesDone)
				p.BytesDone += done
				report(p)
			}
		}
		sha, err := downloadStagedModelFile(ctx, client, file, dest, token, onProgress)
		if err != nil {
			return LocalModelSpec{}, modelDownloadError(mirror, err)
		}
		info, err := os.Stat(dest)
		if err != nil {
			return LocalModelSpec{}, err
		}
		done += info.Size()
		staged = append(staged, stagedModelFile{file: dest, sha: sha})
	}
	spec, err := publishLocalModel(ctx, modelsDir, source, repo, staged)
	if err != nil {
		return LocalModelSpec{}, err
	}
	_ = os.RemoveAll(stage)
	if report != nil {
		report(DownloadProgress{AssetID: slot, BytesDone: done, BytesTotal: done, Stage: "done"})
	}
	return spec, nil
}

func downloadStagedModelFile(ctx context.Context, client *http.Client, file modelDownload, dest, token string, report func(DownloadProgress)) (string, error) {
	// A cancelled projector download leaves its already verified weights available for the retry.
	info, err := os.Lstat(dest)
	if err == nil && info.Mode().IsRegular() && info.Size() > 0 && (file.size == 0 || info.Size() == file.size) {
		report(DownloadProgress{Stage: "verifying", BytesDone: info.Size(), BytesTotal: info.Size()})
		sha, err := hashFileSHA256(ctx, dest)
		if err != nil {
			return "", err
		}
		if file.sha == "" || strings.EqualFold(sha, file.sha) {
			return sha, nil
		}
	}
	return DownloadFileWithHeaders(ctx, client, []string{file.url}, dest, file.sha, file.size, token, report)
}

func resolveModelDownloads(ctx context.Context, client *http.Client, input string, mirror MirrorMode, customMirror, token string) ([]modelDownload, string, string, error) {
	if parsed, err := url.Parse(input); err == nil && parsed.IsAbs() {
		name := path.Base(parsed.Path)
		if !isHTTPURL(parsed) || !modelFilename(name) || projectorFilename(name) {
			return nil, "", "", errors.New("请输入指向主权重 .gguf 或 .bin 文件的 HTTP(S) 直链")
		}
		return []modelDownload{{repoModelFile: repoModelFile{name: name}, url: parsed.String()}}, "url", "", nil
	}
	parts := strings.Split(input, "/")
	if len(parts) < 2 || !validRepoPath(input) || strings.ContainsAny(strings.Join(parts[:2], ""), " 	?#") {
		return nil, "", "", errors.New("模型地址应为 owner/repo、owner/repo/file.gguf 或 HTTP(S) 直链")
	}
	repo := strings.Join(parts[:2], "/")
	var base string
	switch mirror {
	case MirrorHuggingFace:
		base = "https://huggingface.co"
	case MirrorHFMirror:
		base = "https://hf-mirror.com"
	case MirrorCustom:
		base = strings.TrimRight(strings.TrimSpace(customMirror), "/")
		u, err := url.Parse(base)
		if err != nil || !isHTTPURL(u) || u.RawQuery != "" || u.Fragment != "" {
			return nil, "", "", errors.New("请填写有效的自定义镜像 HTTP(S) 地址")
		}
	default:
		mirror = MirrorModelScope
		base = "https://modelscope.cn"
	}
	escapedRepo := escapeModelPath(repo)
	fileBase := base + "/" + escapedRepo + "/resolve/main/"
	listURL := base + "/api/models/" + escapedRepo + "/tree/main?recursive=true"
	if mirror == MirrorModelScope {
		fileBase = base + "/models/" + escapedRepo + "/resolve/master/"
		listURL = base + "/api/v1/models/" + escapedRepo + "/repo/files?Recursive=True"
	}
	var selected []repoModelFile
	if len(parts) > 2 {
		name := strings.Join(parts[2:], "/")
		if !modelFilename(path.Base(name)) || projectorFilename(path.Base(name)) {
			return nil, "", "", errors.New("仓库文件路径必须指向主权重 .gguf 或 .bin")
		}
		selected = []repoModelFile{{name: name}}
		if catalog, err := fetchRepoModelFiles(ctx, client, listURL, mirror, token); err == nil {
			if matched, ok := catalog.byName[name]; ok {
				selected[0] = matched
			}
			if proj := selectProjector(name, catalog.projectors); proj != "" {
				selected = append(selected, catalog.byName[proj])
			}
		} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || isHFAuthError(mirror, err) {
			return nil, "", "", err
		}
	} else {
		catalog, err := fetchRepoModelFiles(ctx, client, listURL, mirror, token)
		if err != nil {
			return nil, "", "", err
		}
		if len(catalog.weights) == 0 {
			return nil, "", "", errors.New("仓库中没有可下载的 .gguf 主权重")
		}
		selected = []repoModelFile{catalog.byName[catalog.weights[0]]}
		if proj := selectProjector(catalog.weights[0], catalog.projectors); proj != "" {
			selected = append(selected, catalog.byName[proj])
		}
	}
	files := make([]modelDownload, 0, len(selected))
	for _, file := range selected {
		files = append(files, modelDownload{repoModelFile: file, url: fileBase + escapeModelPath(file.name)})
	}
	return files, string(mirror), repo, nil
}

func isHTTPURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func validRepoPath(p string) bool {
	return p != "." && p != ".." && !strings.HasPrefix(p, "../") && !strings.HasPrefix(p, "/") &&
		path.Clean(p) == p && !strings.ContainsRune(p, '\\')
}

func escapeModelPath(p string) string { return (&url.URL{Path: p}).EscapedPath() }

type repoModelCatalog struct {
	byName     map[string]repoModelFile
	weights    []string
	projectors []string
}

func fetchRepoModelFiles(ctx context.Context, client *http.Client, listURL string, mirror MirrorMode, token string) (repoModelCatalog, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return repoModelCatalog{}, err
	}
	setBearerToken(req, token)
	resp, err := client.Do(req)
	if err != nil {
		return repoModelCatalog{}, fmt.Errorf("读取模型仓库失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return repoModelCatalog{}, fmt.Errorf("读取模型仓库失败：%w", downloadHTTPStatus(resp.StatusCode))
	}

	decoder := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
	var files []repoModelFile
	if mirror == MirrorModelScope {
		var listing struct {
			Data struct {
				Files []struct {
					Path, Name, Type, SHA256 string
					Size                     int64
				}
			}
		}
		if err := decoder.Decode(&listing); err != nil {
			return repoModelCatalog{}, fmt.Errorf("解析 ModelScope 仓库失败：%w", err)
		}
		for _, file := range listing.Data.Files {
			if file.Type == "tree" || file.Type == "directory" {
				continue
			}
			name := file.Path
			if name == "" {
				name = file.Name
			}
			files = append(files, repoModelFile{name: name, sha: file.SHA256, size: file.Size})
		}
	} else {
		var listing []struct {
			Path, Type string
			Size       int64
			LFS        *struct {
				OID  string
				Size int64
			}
		}
		if err := decoder.Decode(&listing); err != nil {
			return repoModelCatalog{}, fmt.Errorf("解析模型仓库失败：%w", err)
		}
		for _, file := range listing {
			if file.Type != "file" && file.Type != "" {
				continue
			}
			info := repoModelFile{name: file.Path, size: file.Size}
			if file.LFS != nil {
				info.sha = strings.TrimPrefix(file.LFS.OID, "sha256:")
				if file.LFS.Size > 0 {
					info.size = file.LFS.Size
				}
			}
			files = append(files, info)
		}
	}

	byName := make(map[string]repoModelFile, len(files))
	var weights, projectors []string
	for _, file := range files {
		if !validRepoPath(file.name) || !modelFilename(path.Base(file.name)) {
			continue
		}
		if _, err := hex.DecodeString(file.sha); err != nil || len(file.sha) != sha256.Size*2 {
			file.sha = ""
		}
		file.size = max(0, file.size)
		byName[file.name] = file
		if !strings.EqualFold(path.Ext(file.name), ".gguf") {
			continue
		}
		if projectorFilename(path.Base(file.name)) {
			projectors = append(projectors, file.name)
		} else {
			weights = append(weights, file.name)
		}
	}
	slices.Sort(weights)
	slices.Sort(projectors)
	return repoModelCatalog{byName: byName, weights: weights, projectors: projectors}, nil
}

func projectorPrecisionRank(tokens []string) int {
	for _, tok := range tokens {
		switch tok {
		case "f16", "fp16":
			return 4
		case "bf16":
			return 3
		case "q8":
			return 2
		case "f32", "fp32":
			return 1
		}
	}
	return 0
}

func stripProjectorTokens(tokens []string) []string {
	out := make([]string, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "mmproj" || strings.HasPrefix(tok, "mmproj") {
			continue
		}
		switch tok {
		case "f16", "fp16", "bf16", "f32", "fp32":
			continue
		case "q8":
			if i+1 < len(tokens) && tokens[i+1] == "0" {
				i++
			}
			continue
		}
		out = append(out, tok)
	}
	return out
}

func containsTokenSlice(haystack, needle []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		if slices.Equal(haystack[i:i+len(needle)], needle) {
			return true
		}
	}
	return false
}

func selectProjector(weights string, candidates []string) string {
	weightTokens := nameTokens(weights)
	best := ""
	bestScore := 0
	for _, name := range candidates {
		projTokens := nameTokens(name)
		identity := stripProjectorTokens(projTokens)
		score := 100
		if path.Dir(name) == path.Dir(weights) {
			score += 200
		}
		switch {
		case len(identity) == 0:
			// Generic projector name such as mmproj.gguf or mmproj-f16.gguf.
			score += 100
		case containsTokenSlice(weightTokens, identity) || containsTokenSlice(identity, weightTokens):
			score += 400 + len(identity)*10
		default:
			overlap, unmatched := 0, 0
			for _, tok := range identity {
				if slices.Contains(weightTokens, tok) {
					overlap++
				} else {
					unmatched++
				}
			}
			score += overlap*10 - unmatched*15
		}
		score += projectorPrecisionRank(projTokens)
		if best == "" || score > bestScore {
			best, bestScore = name, score
		}
	}
	return best
}

// DownloadFile downloads from candidate urls into destPath using destPath+".part" for Range resume.
func DownloadFile(ctx context.Context, client *http.Client, urls []string, destPath, expectedSHA256 string, expectedSize int64, report func(DownloadProgress)) (string, error) {
	return DownloadFileWithHeaders(ctx, client, urls, destPath, expectedSHA256, expectedSize, "", report)
}

// DownloadFileWithHeaders adds a Bearer token to requests when supplied.
func DownloadFileWithHeaders(ctx context.Context, client *http.Client, urls []string, destPath, expectedSHA256 string, expectedSize int64, bearerToken string, report func(DownloadProgress)) (string, error) {
	if len(urls) == 0 {
		return "", errors.New("没有可用的下载地址")
	}
	if client == nil {
		client = &http.Client{Timeout: 0}
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return "", err
	}
	partPath := destPath + ".part"
	var lastErr error
	for i, rawURL := range urls {
		partPath = destPath + ".part"
		if i > 0 {
			partPath += "." + strconv.Itoa(i)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		err := downloadOneURL(ctx, client, rawURL, partPath, expectedSize, bearerToken, report)
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = err
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	if report != nil {
		var size int64
		if info, err := os.Stat(partPath); err == nil {
			size = info.Size()
		}
		report(DownloadProgress{File: filepath.Base(destPath), BytesDone: size, BytesTotal: max(size, expectedSize), Stage: "verifying"})
	}
	actual, err := hashFileSHA256(ctx, partPath)
	if err != nil {
		return "", err
	}
	if expectedSHA256 != "" && !strings.EqualFold(actual, expectedSHA256) {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("文件校验失败（%s）：SHA-256 不匹配", filepath.Base(destPath))
	}
	if err := os.Rename(partPath, destPath); err != nil {
		return "", err
	}
	return actual, nil
}

func downloadOneURL(ctx context.Context, client *http.Client, rawURL, partPath string, expectedSize int64, bearerToken string, report func(DownloadProgress)) error {
	var existing int64
	if info, err := os.Stat(partPath); err == nil && info.Mode().IsRegular() {
		existing = info.Size()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	setBearerToken(req, bearerToken)
	if existing > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()

	// Handle 416 Range Not Satisfiable by verifying if part file is already complete or restarting.
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && existing > 0 {
		total := expectedSize
		if value, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes */"); ok {
			if reported, err := strconv.ParseInt(value, 10, 64); err == nil && reported >= 0 {
				total = reported
			}
		}
		if total == existing && (expectedSize == 0 || expectedSize == total) {
			return nil
		}
		if err := os.Remove(partPath); err != nil {
			return err
		}
		return downloadOneURL(ctx, client, rawURL, partPath, expectedSize, bearerToken, report)
	}

	var flag int
	var offset int64
	var total int64
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if value := resp.Header.Get("Content-Range"); value != "" {
			rangePart, totalPart, ok := strings.Cut(strings.TrimPrefix(value, "bytes "), "/")
			if !ok || !strings.HasPrefix(value, "bytes ") || !strings.HasPrefix(rangePart, strconv.FormatInt(existing, 10)+"-") {
				return errors.New("下载服务返回了无效的续传范围")
			}
			total, _ = strconv.ParseInt(totalPart, 10, 64)
		}
		flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		offset = existing
		if total <= 0 {
			total = expectedSize
			if total <= 0 && resp.ContentLength > 0 {
				total = existing + resp.ContentLength
			}
		}
	case http.StatusOK:
		flag = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		offset = 0
		if resp.ContentLength > 0 {
			total = resp.ContentLength
		} else {
			total = expectedSize
		}
	default:
		return downloadHTTPStatus(resp.StatusCode)
	}

	out, err := os.OpenFile(partPath, flag, 0600)
	if err != nil {
		return err
	}
	defer out.Close()

	buf := make([]byte, 256<<10)
	done := offset
	started := time.Now()
	lastEmit := time.Time{}
	baseName := strings.TrimSuffix(filepath.Base(partPath), ".part")
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			now := time.Now()
			if report != nil && (lastEmit.IsZero() || now.Sub(lastEmit) >= 120*time.Millisecond) {
				elapsed := max(now.Sub(started).Seconds(), 0.05)
				speed := float64(done-offset) / elapsed
				report(DownloadProgress{
					File:       baseName,
					BytesDone:  done,
					BytesTotal: max(total, done),
					SpeedBPS:   speed,
					Stage:      "downloading",
				})
				lastEmit = now
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if done == 0 {
		return errors.New("下载服务返回了空文件")
	}
	if expectedSize > 0 && done != expectedSize || total > 0 && done != total {
		return fmt.Errorf("模型下载大小不符：已收到 %d 字节", done)
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if report != nil {
		report(DownloadProgress{
			File:       baseName,
			BytesDone:  done,
			BytesTotal: max(total, done),
			Stage:      "downloading",
		})
	}
	return nil
}

// DownloadAndExtractRuntime downloads the prebuilt llama-server archive for archive.Target and extracts binaries.
func DownloadAndExtractRuntime(ctx context.Context, client *http.Client, runtimeRoot string, archive RuntimeArchive, mirror MirrorMode, customMirror string, report func(DownloadProgress)) (string, error) {
	targetDir := filepath.Join(runtimeRoot, archive.Tag, archive.Target)
	if serverPath, ok := FindInstalledRuntime(targetDir); ok {
		return serverPath, nil
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return "", err
	}
	archivePath := filepath.Join(targetDir, archive.ArchiveName)
	urls := ResolveRuntimeURLs(archive, mirror, customMirror)
	if _, err := DownloadFile(ctx, client, urls, archivePath, archive.SHA256, 0, func(p DownloadProgress) {
		if report != nil {
			p.AssetID = "runtime:" + archive.Target
			if p.BytesTotal == 0 {
				p.BytesTotal = archive.SizeBytes
			}
			report(p)
		}
	}); err != nil {
		return "", err
	}
	defer os.Remove(archivePath)

	if report != nil {
		report(DownloadProgress{AssetID: "runtime:" + archive.Target, File: archive.ArchiveName, Stage: "extracting"})
	}
	var err error
	if strings.HasSuffix(strings.ToLower(archive.ArchiveName), ".zip") {
		err = extractRuntimeZip(archivePath, targetDir)
	} else {
		err = extractRuntimeTarGz(archivePath, targetDir)
	}
	if err != nil {
		return "", fmt.Errorf("解压运行时失败：%w", err)
	}
	serverPath, ok := FindInstalledRuntime(targetDir)
	if !ok {
		return "", errors.New("运行时压缩包中缺少 llama-server 可执行文件")
	}
	if report != nil {
		report(DownloadProgress{AssetID: "runtime:" + archive.Target, File: archive.ArchiveName, Stage: "done"})
	}
	return serverPath, nil
}

func isRuntimePayloadFile(name string) bool {
	base := filepath.Base(name)
	lower := strings.ToLower(base)
	if lower == "llama-server" || lower == "llama-server.exe" {
		return true
	}
	if strings.HasSuffix(lower, ".dylib") || strings.HasSuffix(lower, ".dll") || strings.HasSuffix(lower, ".metal") || strings.HasSuffix(lower, ".metallib") {
		return true
	}
	if strings.Contains(lower, ".so") && (strings.HasSuffix(lower, ".so") || strings.Contains(lower, ".so.")) {
		return true
	}
	return false
}

func extractRuntimeTarGz(archivePath, targetDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeSymlink {
			continue
		}
		if !isRuntimePayloadFile(hdr.Name) {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
			continue
		}
		dest := filepath.Join(targetDir, base)
		if hdr.Typeflag == tar.TypeSymlink {
			linkTarget := filepath.Base(hdr.Linkname)
			if linkTarget == "" || linkTarget == "." || linkTarget == ".." {
				continue
			}
			_ = os.Remove(dest)
			if err := os.Symlink(linkTarget, dest); err != nil {
				return err
			}
			continue
		}
		mode := os.FileMode(0644)
		if strings.HasPrefix(strings.ToLower(base), "llama-server") || hdr.Mode&0111 != 0 {
			mode = 0755
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, tr)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
}

func extractRuntimeZip(archivePath, targetDir string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || !isRuntimePayloadFile(zf.Name) {
			continue
		}
		base := filepath.Base(zf.Name)
		if base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
			continue
		}
		dest := filepath.Join(targetDir, base)
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if runtime.GOOS != "windows" && strings.HasPrefix(strings.ToLower(base), "llama-server") {
			mode = 0755
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func setBearerToken(req *http.Request, token string) {
	if token = strings.TrimSpace(token); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
}

func copyWithContext(ctx context.Context, out io.Writer, in io.Reader) (int64, error) {
	buf := make([]byte, 256<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := in.Read(buf)
		if n > 0 {
			written, err := out.Write(buf[:n])
			total += int64(written)
			if err != nil {
				return total, err
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

func hashFileSHA256(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := copyWithContext(ctx, sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

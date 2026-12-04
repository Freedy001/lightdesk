package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
)

const HFTokenRequiredMessage = "使用 Hugging Face 下载模型前，请先填写有效的 Access Token"

var ErrHFAccess = errors.New("Hugging Face 拒绝访问，请检查 Access Token 和仓库读取权限")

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

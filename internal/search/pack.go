package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const llamaVersion = "v1.1.0"

type artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type modelFiles struct {
	Weights   artifact `json:"weights"`
	Projector artifact `json:"projector"`
}

type modelPack struct {
	Schema    int        `json:"schema"`
	LlamaCPP  string     `json:"llama_cpp"`
	Server    artifact   `json:"server"`
	Libraries []artifact `json:"libraries,omitempty"`
	Embedding modelFiles `json:"embedding"`
	Reranker  modelFiles `json:"reranker"`
}

// LoadRuntime verifies a local model pack before it can start a model process.
func LoadRuntime(ctx context.Context, dir string) (*Runtime, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return nil, errors.New("按内容搜索需要 Apple Silicon Mac")
	}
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
	if pack.Schema != 1 || pack.LlamaCPP != llamaVersion {
		return nil, fmt.Errorf("需要 Lightdesk 格式的 %s 模型包", llamaVersion)
	}
	assets := []*artifact{
		&pack.Server, &pack.Embedding.Weights, &pack.Embedding.Projector,
		&pack.Reranker.Weights, &pack.Reranker.Projector,
	}
	for i := range pack.Libraries {
		assets = append(assets, &pack.Libraries[i])
	}
	for _, asset := range assets {
		if err := verifyArtifact(ctx, root, asset); err != nil {
			return nil, fmt.Errorf("校验 %s：%w", asset.Path, err)
		}
	}
	if info, err := os.Stat(pack.Server.Path); err != nil || info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("模型包中的 llama-server 无法执行")
	}
	return newRuntime(pack), nil
}

func verifyArtifact(ctx context.Context, root string, entry *artifact) error {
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
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		sum.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	actual := hex.EncodeToString(sum.Sum(nil))
	if !strings.EqualFold(actual, entry.SHA256) {
		return errors.New("SHA-256 校验失败")
	}
	entry.Path, entry.SHA256 = path, actual
	return nil
}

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
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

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

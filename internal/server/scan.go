package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"lightdesk/internal/server/platform"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	firstMetadataBatch = 8
	metadataBatch      = 32
)

type ScanUpdate struct {
	Root        string
	Total       int // -1 until directory discovery is complete
	Photos      []Photo
	Directories []string // Sent once when directory discovery finishes.
}

func (l *Library) Scan(ctx context.Context, root string, progress func(Progress)) (Result, error) {
	return l.ScanWithUpdates(ctx, root, progress, nil)
}

func ComparePhotos(a, b Photo) int {
	if order := cmp.Compare(b.Taken, a.Taken); order != 0 {
		return order
	}
	if order := cmp.Compare(a.Path, b.Path); order != 0 {
		return order
	}
	return cmp.Compare(a.AssetID, b.AssetID)
}

// ScanWithUpdates reports the discovered total and publishes previewable batches.
// The receiver owns the update slices. Only a complete scan replaces the copy index.
func (l *Library) ScanWithUpdates(ctx context.Context, root string, progress func(Progress), onUpdate func(ScanUpdate)) (Result, error) {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	root, err := filepath.Abs(strings.TrimSpace(root))
	if err != nil {
		return Result{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return Result{}, err
	}
	st, err := os.Stat(root)
	if err != nil {
		return Result{}, err
	}
	if !st.IsDir() {
		return Result{}, errors.New("请选择文件夹")
	}
	result := Result{Root: root, Photos: []Photo{}, Warnings: []string{}}
	scope := platform.SourceIdentity(root, st)

	l.mu.Lock()
	l.stagedRoot, l.staged = root, make(map[string]Photo)
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.stagedRoot, l.staged = "", nil
		l.mu.Unlock()
	}()
	total := -1
	directoriesSent := false
	publish := func(batch []Photo) {
		if onUpdate == nil || ctx.Err() != nil {
			return
		}
		l.mu.Lock()
		for _, p := range batch {
			l.staged[p.ID] = p
		}
		l.mu.Unlock()
		update := ScanUpdate{Root: root, Total: total, Photos: slices.Clone(batch)}
		if total >= 0 && !directoriesSent {
			update.Directories = slices.Clone(result.Directories)
			directoriesSent = true
		}
		onUpdate(update)
	}

	db, cacheErr := l.openCache(ctx)
	var cached map[string]metadataRow
	if cacheErr == nil {
		defer db.Close()
		cached, cacheErr = loadMetadata(ctx, db, scope, time.Now().AddDate(0, 0, -CacheRetentionDays))
	}
	if cacheErr != nil {
		result.Warnings = append(result.Warnings, "无法读取扫描索引："+cacheErr.Error())
	}
	valid := make(map[string]bool)
	var missing []int
	var ready []Photo
	complete := true
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if path == root {
				return walkErr
			}
			complete = false
			result.Warnings = append(result.Warnings, path+": "+walkErr.Error())
			return nil
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			result.Directories = append(result.Directories, path)
			return nil
		}
		// AppleDouble sidecars can have a supported image extension.
		if strings.HasPrefix(d.Name(), "._") || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		kind := supported(d.Name())
		if kind == "" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			complete = false
			result.Warnings = append(result.Warnings, err.Error())
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		t := info.ModTime()
		p := Photo{ID: key(scope+"\x00"+rel, info.Size(), t.UnixNano()), Name: d.Name(),
			Path: path, relativePath: rel, Kind: kind, Size: info.Size(), Modified: t.UnixNano(),
			Date: t.Format("2006-01-02"), Taken: t.Format("2006-01-02 15:04:05"), DateSource: "文件修改时间"}
		row, hit := cached[rel]
		if hit && row.Size == p.Size && row.Modified == p.Modified {
			p.applyMetadata(row)
			valid[p.ID] = true
			result.CacheHits++
			ready = append(ready, p)
			if len(ready) >= 256 {
				publish(ready)
				ready = ready[:0]
			}
		} else {
			missing = append(missing, len(result.Photos))
		}
		result.Photos = append(result.Photos, p)
		if len(result.Photos)%100 == 0 {
			progress(Progress{Phase: "发现照片", Done: len(result.Photos), Name: d.Name()})
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	total = len(result.Photos)
	publish(ready)
	ready = ready[:0]

	tool := Exiftool()
	if tool == "" && len(missing) > 0 {
		result.Warnings = append(result.Warnings, "未安装 ExifTool，缺少元数据的照片暂用文件修改时间。")
	}
	// For photos without cached metadata, use modification time to prioritize
	// recent files. The first batch is small so the gallery can appear earlier.
	slices.SortFunc(missing, func(a, b int) int {
		return ComparePhotos(result.Photos[a], result.Photos[b])
	})
	for start, batchNumber := 0, 1; start < len(missing); batchNumber++ {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		batchSize := metadataBatch
		if start == 0 && onUpdate != nil && result.CacheHits == 0 {
			batchSize = firstMetadataBatch
		}
		end := min(start+batchSize, len(missing))
		indices := missing[start:end]
		if tool != "" {
			result.MetadataReads += len(indices)
			if err := readMetadata(ctx, tool, result.Photos, indices, valid); err != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("第 %d 批元数据读取不完整，部分日期使用文件修改时间", batchNumber))
			}
		}
		for _, i := range indices {
			readVideoMetadata(ctx, &result.Photos[i], valid)
			ready = append(ready, result.Photos[i])
		}
		publish(ready)
		ready = ready[:0]
		progress(Progress{Phase: "读取拍摄日期", Done: result.CacheHits + end, Total: len(result.Photos)})
		start = end
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if db != nil && cacheErr == nil {
		if err := saveMetadata(ctx, db, scope, result.Photos, valid, complete, time.Now()); err != nil {
			result.Warnings = append(result.Warnings, "无法更新扫描索引："+err.Error())
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	slices.SortFunc(result.Photos, ComparePhotos)

	l.mu.Lock()
	l.root = root
	l.photoSource = PhotoSource{Root: root, ID: scope, Complete: complete}
	l.photos = make(map[string]Photo, len(result.Photos))
	for _, p := range result.Photos {
		l.photos[p.ID] = p
	}
	l.mu.Unlock()
	return result, nil
}

func (p *Photo) applyMetadata(r metadataRow) {
	p.Taken, p.DateSource = r.Taken, r.DateSource
	p.Date = r.Taken[:10]
	p.Orientation, p.PreviewStart, p.PreviewLength = r.Orientation, r.PreviewStart, r.PreviewLength
	p.Duration = r.Duration
}

func readMetadata(ctx context.Context, tool string, photos []Photo, indices []int, valid map[string]bool) error {
	args := []string{"-json", "-DateTimeOriginal", "-CreateDate", "-Orientation", "-PreviewImageStart",
		"-PreviewImageLength", "-n", "-charset", "filename=UTF8", "--"}
	index := make(map[string]int, len(indices))
	for _, i := range indices {
		args = append(args, photos[i].Path)
		index[photos[i].Path] = i
	}
	batchCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(batchCtx, tool, args...).Output()
	var rows []struct {
		SourceFile         string
		DateTimeOriginal   string
		CreateDate         string
		Orientation        int
		PreviewImageStart  int64
		PreviewImageLength int64
		Error              string
	}
	if parseErr := json.Unmarshal(out, &rows); parseErr != nil {
		return errors.Join(err, parseErr)
	}
	for _, row := range rows {
		i, ok := index[row.SourceFile]
		if !ok || row.Error != "" {
			continue
		}
		p := &photos[i]
		p.Orientation = row.Orientation
		p.PreviewStart, p.PreviewLength = row.PreviewImageStart, row.PreviewImageLength
		value, source := row.DateTimeOriginal, "EXIF 拍摄时间"
		if value == "" {
			value, source = row.CreateDate, "EXIF 创建时间"
		}
		if len(value) >= 19 {
			if t, parseErr := time.Parse("2006:01:02 15:04:05", value[:19]); parseErr == nil {
				p.Taken, p.DateSource = t.Format("2006-01-02 15:04:05"), source
				p.Date = p.Taken[:10]
			}
		}
		delete(index, row.SourceFile)
		valid[p.ID] = true
	}
	if len(index) != 0 && err == nil {
		err = errors.New("部分照片缺少元数据结果")
	}
	return err
}

func readVideoMetadata(ctx context.Context, p *Photo, valid map[string]bool) {
	if p.IsVideo() && ctx.Err() == nil {
		p.Duration = platform.VideoDuration(p.Path)
		if p.Duration > 0 {
			valid[p.ID] = true
		}
	}
}

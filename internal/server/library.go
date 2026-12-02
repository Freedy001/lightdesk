package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lightdesk/internal/server/jpegorient"
	"lightdesk/internal/server/platform"
)

const VideoKind = "视频"

type Photo struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Path          string  `json:"path"`
	AssetID       string  `json:"assetID,omitempty"`
	Duration      float64 `json:"duration,omitempty"`
	Date          string  `json:"date"`
	Taken         string  `json:"taken"`
	DateSource    string  `json:"dateSource"`
	Kind          string  `json:"kind"`
	Size          int64   `json:"size"`
	Width         int     `json:"width,omitempty"`
	Height        int     `json:"height,omitempty"`
	Modified      int64   `json:"modified"`
	Orientation   int     `json:"orientation"`
	PreviewStart  int64   `json:"-"`
	PreviewLength int64   `json:"-"`
	relativePath  string
}

func (p Photo) IsVideo() bool { return p.Kind == VideoKind }

type Progress struct {
	Phase       string `json:"phase"`
	Done        int    `json:"done"`
	Total       int    `json:"total"`
	Name        string `json:"name"`
	BytesDone   int64
	Transferred int64
}
type Result struct {
	Photos                   []Photo  `json:"photos"`
	Root                     string   `json:"root"`
	Directories              []string `json:"directories"`
	Warnings                 []string `json:"warnings"`
	CacheHits, MetadataReads int
}
type CopyResult struct {
	Copied      int      `json:"copied"`
	Skipped     int      `json:"skipped"`
	Bytes       int64    `json:"bytes"`
	Errors      []string `json:"errors"`
	Cancelled   bool     `json:"cancelled"`
	Transferred int64
}
type Library struct {
	scanMu        sync.Mutex
	mu            sync.RWMutex
	photos        map[string]Photo
	root, cache   string
	imageCache    string
	photoSource   PhotoSource
	staged        map[string]Photo
	stagedRoot    string
	previewSlots  chan struct{}
	thumbGenSlots chan struct{}
	TrashFile     func(string) (string, error)
}

func New(cache string) *Library {
	var imageCache string
	if cache != "" {
		imageCache = filepath.Join(cache, "images")
	}
	return &Library{
		photos:        map[string]Photo{},
		cache:         cache,
		imageCache:    imageCache,
		previewSlots:  make(chan struct{}, 2),
		thumbGenSlots: make(chan struct{}, 4),
	}
}
func Exiftool() string {
	for _, p := range []string{"exiftool", "/opt/homebrew/bin/exiftool", "/usr/local/bin/exiftool"} {
		if v, e := exec.LookPath(p); e == nil {
			return v
		}
	}
	return ""
}
func supported(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mov", ".mp4":
		if platform.SupportsNativeMedia {
			return VideoKind
		}
	case ".arw", ".dng":
		return "RAW"
	case ".jpg", ".jpeg":
		return "JPEG"
	case ".heic", ".heif":
		return "HEIC"
	case ".png":
		return "PNG"
	case ".gif":
		return "GIF"
	case ".webp":
		return "WebP"
	case ".bmp":
		return "BMP"
	case ".tif", ".tiff":
		return "TIFF"
	}
	return ""
}
func key(p string, size int64, modified int64) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("preview-v3|%s|%d|%d", p, size, modified)))
	return hex.EncodeToString(h[:])
}
func inside(root, path string) bool {
	r, e := filepath.Rel(root, path)
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}
func source(root string, p Photo) (*os.File, error) {
	real, e := filepath.EvalSymlinks(p.Path)
	if e != nil {
		return nil, e
	}
	if real != p.Path || !inside(root, real) {
		return nil, errors.New("来源路径已改变，请重新扫描")
	}
	f, e := os.Open(real)
	if e != nil {
		return nil, e
	}
	s, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	if !s.Mode().IsRegular() || s.Size() != p.Size || s.ModTime().UnixNano() != p.Modified {
		f.Close()
		return nil, errors.New("文件已改变，请重新扫描")
	}
	return f, nil
}
func (l *Library) Copy(ctx context.Context, ids []string, dest string, byDate bool, progress func(Progress)) (CopyResult, error) {
	result := CopyResult{Errors: []string{}}
	if len(ids) == 0 {
		return result, errors.New("请先选择照片")
	}
	dest, e := filepath.Abs(dest)
	if e != nil {
		return result, e
	}
	dest, e = filepath.EvalSymlinks(dest)
	if e != nil {
		return result, e
	}
	st, e := os.Stat(dest)
	if e != nil || !st.IsDir() {
		return result, errors.New("复制目标必须是已有文件夹")
	}
	l.mu.RLock()
	root, photos := l.root, l.photos
	l.mu.RUnlock()
	if inside(root, dest) {
		return result, errors.New("请选择来源目录之外的目标，避免写入相机存储卡")
	}
	seen := map[string]bool{}
	var settledBytes int64
	buf := make([]byte, 1024*1024)
	passesByDir := make(map[string]int64)
	for i, id := range ids {
		if ctx.Err() != nil {
			result.Cancelled = true
			break
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		p, ok := photos[id]
		if !ok {
			result.Errors = append(result.Errors, "未知文件，请重新扫描")
			progress(Progress{Phase: "复制照片", Done: i + 1, Total: len(ids), BytesDone: settledBytes, Transferred: result.Transferred})
			continue
		}
		report := func(done int, bytes int64) {
			progress(Progress{Phase: "复制照片", Done: done, Total: len(ids), Name: p.Name,
				BytesDone: settledBytes + bytes, Transferred: result.Transferred})
		}
		target := dest
		if byDate {
			target = filepath.Join(dest, p.Date)
		}
		e = func() error {
			if e := os.MkdirAll(target, 0755); e != nil {
				return e
			}
			real, e := filepath.EvalSymlinks(target)
			if e != nil {
				return e
			}
			if !inside(dest, real) || inside(root, real) {
				return errors.New("目标包含指向其他目录的符号链接")
			}
			final := filepath.Join(real, p.Name)
			if _, e := os.Lstat(final); e == nil {
				result.Skipped++
				return nil
			} else if !os.IsNotExist(e) {
				return e
			}
			src, e := source(root, p)
			if e != nil {
				return e
			}
			defer src.Close()
			tmp, e := os.CreateTemp(real, ".a7c-copy-*")
			if e != nil {
				return e
			}
			defer os.Remove(tmp.Name())
			defer tmp.Close()
			passes := passesByDir[real]
			if passes == 0 {
				passes = platform.CopyPasses(real)
				passesByDir[real] = passes
			}
			var written, logical int64
			advance := func(n int) {
				written += int64(n)
				next := min(p.Size, written/passes)
				result.Transferred += next - logical
				logical = next
				report(i, logical)
			}
			var total int64
			for {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				n, re := src.Read(buf)
				if n > 0 {
					wn, we := tmp.Write(buf[:n])
					total += int64(wn)
					if we != nil {
						return we
					}
					if wn != n {
						return io.ErrShortWrite
					}
					advance(wn)
				}
				if re == io.EOF {
					break
				}
				if re != nil {
					return re
				}
			}
			if total != p.Size {
				return errors.New("文件大小发生变化")
			}
			if e = tmp.Sync(); e != nil {
				return e
			}
			if e = tmp.Close(); e != nil {
				return e
			}
			if e = os.Chtimes(tmp.Name(), time.Now(), time.Unix(0, p.Modified)); e != nil {
				return e
			}
			// Hard link publishes the completed file atomically without overwriting existing files.
			if e = os.Link(tmp.Name(), final); e != nil {
				if os.IsExist(e) {
					result.Skipped++
					return nil
				}
				// FAT/exFAT cannot create hard links. Reserve the final name exclusively,
				// then remove an incomplete file on cancellation or failure.
				in, err := os.Open(tmp.Name())
				if err != nil {
					return err
				}
				defer in.Close()
				out, err := os.OpenFile(final, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
				if os.IsExist(err) {
					result.Skipped++
					return nil
				}
				if err != nil {
					return err
				}
				complete := false
				defer func() {
					out.Close()
					if !complete {
						os.Remove(final)
					}
				}()
				for {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					n, re := in.Read(buf)
					if n > 0 {
						wn, we := out.Write(buf[:n])
						if we != nil {
							return we
						}
						if wn != n {
							return io.ErrShortWrite
						}
						advance(wn)
					}
					if re == io.EOF {
						break
					}
					if re != nil {
						return re
					}
				}
				if err = out.Sync(); err != nil {
					return err
				}
				if err = out.Close(); err != nil {
					return err
				}
				if err = os.Chtimes(final, time.Now(), time.Unix(0, p.Modified)); err != nil {
					return err
				}
				complete = true
			}
			result.Copied++
			result.Bytes += total
			return nil
		}()
		if e != nil {
			if ctx.Err() != nil {
				result.Cancelled = true
				break
			}
			result.Errors = append(result.Errors, p.Name+": "+e.Error())
		}
		settledBytes += p.Size
		report(i+1, 0)
	}
	return result, nil
}

func (l *Library) previewPhoto(id string) (string, Photo, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	root := l.stagedRoot
	p, ok := l.staged[id]
	if !ok {
		root = l.root
		p, ok = l.photos[id]
	}
	return root, p, ok
}

func (l *Library) previewCachePath(id string) string {
	return filepath.Join(l.imageCache, id+".jpg")
}

// OpenPreview opens the image for a photo in the current scan. The caller closes it.
func (l *Library) OpenPreview(ctx context.Context, id string) (*os.File, error) {
	root, p, ok := l.previewPhoto(id)
	if !ok {
		return nil, os.ErrNotExist
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if p.IsVideo() {
		return nil, errors.New("请使用视频播放器打开此文件")
	}
	if p.Kind != "RAW" && p.Kind != "HEIC" {
		return source(root, p)
	}
	if l.imageCache == "" {
		return nil, errors.New("图片缓存目录未设置")
	}
	// A registered photo's cache is independent of camera I/O and worker slots.
	output := l.previewCachePath(p.ID)
	if f, e := os.Open(output); e == nil {
		return f, nil
	}
	select {
	case l.previewSlots <- struct{}{}:
		defer func() { <-l.previewSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if f, e := os.Open(output); e == nil {
		return f, nil
	}
	src, e := source(root, p)
	if e != nil {
		return nil, e
	}
	src.Close()
	if e = os.MkdirAll(l.imageCache, 0700); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	data, _ := readEmbeddedPreview(p)
	if tool := Exiftool(); len(data) == 0 && tool != "" {
		tags := []string{"-JpgFromRaw", "-PreviewImage", "-ThumbnailImage"}
		if strings.EqualFold(filepath.Ext(p.Path), ".arw") {
			tags[0], tags[1] = tags[1], tags[0]
		}
		for _, tag := range tags {
			data, _ = exec.CommandContext(ctx, tool, "-b", tag, "--", p.Path).Output()
			if len(data) > 3 && data[0] == 0xff && data[1] == 0xd8 {
				break
			}
			data = nil
		}
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	tmp, e := os.CreateTemp(l.imageCache, "preview-*.jpg")
	if e != nil {
		return nil, e
	}
	name := tmp.Name()
	tmp.Close()
	defer os.Remove(name)
	if len(data) > 0 {
		data, e = jpegorient.OrientJPEG(data, p.Orientation)
		if e == nil {
			e = os.WriteFile(name, data, 0600)
		}
	} else {
		e = exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", "-Z", "2400", p.Path, "--out", name).Run()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if e != nil {
		return nil, fmt.Errorf("无法生成预览：%w", e)
	}
	if e = os.Rename(name, output); e != nil {
		return nil, e
	}
	return os.Open(output)
}

// VideoPath validates a video from the current scan before handing it to AVFoundation.
func (l *Library) VideoPath(id string) (string, error) {
	root, p, ok := l.previewPhoto(id)
	if !ok || !p.IsVideo() {
		return "", os.ErrNotExist
	}
	f, err := source(root, p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return f.Name(), nil
}

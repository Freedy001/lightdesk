package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lightdesk/internal/library/export"
	"lightdesk/internal/library/media"
	"lightdesk/internal/platform"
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

type Progress = export.Progress

type Result struct {
	Photos                   []Photo  `json:"photos"`
	Root                     string   `json:"root"`
	Directories              []string `json:"directories"`
	Warnings                 []string `json:"warnings"`
	CacheHits, MetadataReads int
}

type CopyResult = export.Result
type Library struct {
	scanMu        sync.Mutex
	mu            sync.RWMutex
	photos        map[string]Photo
	root, cache   string
	imageCache    string
	photoSource   PhotoSource
	systemSource  PhotoSource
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

// IsSupportedMedia reports whether filename has a supported photo or video extension.
func IsSupportedMedia(name string) bool {
	return supported(name) != ""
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
	return export.PathInside(root, path)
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
	l.mu.RLock()
	root, photos := l.root, l.photos
	l.mu.RUnlock()
	batch := export.Batch{Dest: dest, LocalRoot: root, ByDate: byDate, Local: true, Report: progress}
	result, _, err := export.Run(ctx, batch, ids, func(id string) (string, export.ItemMeta, bool) {
		l.mu.RLock()
		photo, ok := photos[id]
		l.mu.RUnlock()
		return id, export.ItemMeta{
			Name:     photo.Name,
			Date:     photo.Date,
			Size:     photo.Size,
			Modified: photo.Modified,
		}, ok
	}, func(item *export.Item) error {
		id := ids[item.Index()]
		l.mu.RLock()
		photo := photos[id]
		l.mu.RUnlock()
		return item.CopyLocal(ctx, func() (*os.File, error) {
			return source(root, photo)
		})
	})
	return result, err
}

// CopySystemPhotos copies the primary original resource for each Photos asset.
func CopySystemPhotos(ctx context.Context, photos []Photo, dest string, byDate bool, report func(Progress)) (CopyResult, error) {
	return export.CopySystemPhotos(ctx, toExportSystemPhotos(photos), dest, byDate, report)
}

// StageSystemPhotos prepares files for the clipboard in a private temporary directory.
func StageSystemPhotos(ctx context.Context, photos []Photo, report func(Progress)) (CopyResult, []string, error) {
	return export.StageSystemPhotos(ctx, toExportSystemPhotos(photos), report)
}

func toExportSystemPhotos(photos []Photo) []export.SystemPhoto {
	items := make([]export.SystemPhoto, len(photos))
	for i, p := range photos {
		items[i] = export.SystemPhoto{
			AssetID:  p.AssetID,
			Name:     p.Name,
			Date:     p.Date,
			Modified: p.Modified,
		}
	}
	return items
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
	return l.openPreview(ctx, root, p)
}

func (l *Library) openPreview(ctx context.Context, root string, p Photo) (*os.File, error) {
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
	data, _ := media.ReadEmbeddedPreview(p.Path, p.Size, p.PreviewStart, p.PreviewLength)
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
		data, e = media.OrientJPEG(data, p.Orientation)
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

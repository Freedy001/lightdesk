package export

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"lightdesk/internal/platform"
)

// SystemPhoto identifies a macOS Photos asset for original export or clipboard staging.
type SystemPhoto struct {
	AssetID  string
	Name     string
	Date     string
	Modified int64
}

// CopySystemPhotos copies the primary original resource for each Photos asset.
func CopySystemPhotos(ctx context.Context, photos []SystemPhoto, dest string, byDate bool, report func(Progress)) (Result, error) {
	result, _, err := CopySystemPhotosWithReader(ctx, photos, dest, byDate, false, report, platform.ReadSystemPhotoOriginal)
	return result, err
}

// StageSystemPhotos prepares files for the clipboard in a private temporary directory.
func StageSystemPhotos(ctx context.Context, photos []SystemPhoto, report func(Progress)) (Result, []string, error) {
	dir, err := os.MkdirTemp("", "lightdesk-clipboard-*")
	if err != nil {
		return Result{}, nil, err
	}
	result, paths, err := CopySystemPhotosWithReader(ctx, photos, dir, false, true, report, platform.ReadSystemPhotoOriginal)
	if err != nil || result.Cancelled || ctx.Err() != nil || len(paths) == 0 {
		os.RemoveAll(dir)
		return result, nil, err
	}
	return result, paths, nil
}

// CopySystemPhotosWithReader runs the system Photos export pipeline using a custom asset reader.
func CopySystemPhotosWithReader(ctx context.Context, photos []SystemPhoto, dest string, byDate, clipboard bool, report func(Progress),
	read func(context.Context, string, platform.ReceivePhotoOriginal) error,
) (Result, []string, error) {
	batch := Batch{Dest: dest, ByDate: byDate, Clipboard: clipboard, Report: report}
	return Run(ctx, batch, photos, func(photo SystemPhoto) (string, ItemMeta, bool) {
		return photo.AssetID, ItemMeta{
			Name:     photo.Name,
			Date:     photo.Date,
			Modified: photo.Modified,
		}, true
	}, func(item *Item) error {
		assetID := photos[item.index].AssetID
		return read(ctx, assetID, func(name string, write func(io.Writer) error) error {
			return item.copyPhotoOriginal(ctx, name, write)
		})
	})
}

func (item *Item) copyPhotoOriginal(ctx context.Context, name string, write func(io.Writer) error) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return errors.New("照片图库未提供有效的原始文件名")
	}
	item.name = name
	final, err := item.Destination()
	if err != nil || final == "" {
		return err
	}
	var modified time.Time
	if item.meta.Modified != 0 {
		modified = time.Unix(0, item.meta.Modified)
	}
	return item.Publish(ctx, final, ".lightdesk-copy-*", modified, func(dst io.Writer) (int64, error) {
		writer := photoCopyWriter{Writer: dst, advance: func(n int) {
			item.batch.result.Transferred += int64(n)
			item.ReportProgress(item.index, 0)
		}}
		if err := write(&writer); err != nil {
			return writer.bytes, err
		}
		if writer.bytes == 0 {
			return 0, errors.New("照片图库返回了空文件")
		}
		return writer.bytes, nil
	}, func(int) {})
}

type photoCopyWriter struct {
	io.Writer
	bytes   int64
	advance func(int)
}

func (w *photoCopyWriter) Write(data []byte) (int, error) {
	n, err := w.Writer.Write(data)
	w.bytes += int64(n)
	w.advance(n)
	return n, err
}

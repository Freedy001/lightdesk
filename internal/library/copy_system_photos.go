package library

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"lightdesk/internal/platform"
)

// CopySystemPhotos copies the primary original resource for each Photos asset.
func CopySystemPhotos(ctx context.Context, photos []Photo, dest string, byDate bool, report func(Progress)) (CopyResult, error) {
	result, _, err := copySystemPhotos(ctx, photos, dest, byDate, false, report, platform.ReadSystemPhotoOriginal)
	return result, err
}

// StageSystemPhotos prepares files for the clipboard in a private temporary directory.
func StageSystemPhotos(ctx context.Context, photos []Photo, report func(Progress)) (CopyResult, []string, error) {
	dir, err := os.MkdirTemp("", "lightdesk-clipboard-*")
	if err != nil {
		return CopyResult{}, nil, err
	}
	result, paths, err := copySystemPhotos(ctx, photos, dir, false, true, report, platform.ReadSystemPhotoOriginal)
	if err != nil || result.Cancelled || ctx.Err() != nil || len(paths) == 0 {
		os.RemoveAll(dir)
		return result, nil, err
	}
	return result, paths, nil
}

func copySystemPhotos(ctx context.Context, photos []Photo, dest string, byDate, clipboard bool, report func(Progress),
	read func(context.Context, string, platform.ReceivePhotoOriginal) error,
) (CopyResult, []string, error) {
	batch := copyBatch{dest: dest, byDate: byDate, clipboard: clipboard, report: report}
	return runCopyPipeline(ctx, batch, photos, func(photo Photo) (string, Photo, bool) {
		return photo.AssetID, photo, true
	}, func(item *copyItem) error {
		return read(ctx, item.photo.AssetID, func(name string, write func(io.Writer) error) error {
			return item.copyPhotoOriginal(ctx, name, write)
		})
	})
}

func (item *copyItem) copyPhotoOriginal(ctx context.Context, name string, write func(io.Writer) error) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return errors.New("照片图库未提供有效的原始文件名")
	}
	item.name = name
	final, err := item.destination()
	if err != nil || final == "" {
		return err
	}
	var modified time.Time
	if item.photo.Modified != 0 {
		modified = time.Unix(0, item.photo.Modified)
	}
	return item.publish(ctx, final, ".lightdesk-copy-*", modified, func(dst io.Writer) (int64, error) {
		writer := photoCopyWriter{Writer: dst, advance: func(n int) {
			item.batch.result.Transferred += int64(n)
			item.progress(item.index, 0)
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

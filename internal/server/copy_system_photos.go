package server

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lightdesk/internal/server/platform"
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
	var result CopyResult
	if len(photos) == 0 {
		return result, nil, errors.New("请先选择照片")
	}
	dest, err := resolveCopyDestination(dest)
	if err != nil {
		return result, nil, err
	}
	seen := make(map[string]bool, len(photos))
	var paths []string
	buf := make([]byte, 1024*1024)
	for i, photo := range photos {
		if ctx.Err() != nil {
			result.Cancelled = true
			break
		}
		if seen[photo.AssetID] {
			continue
		}
		seen[photo.AssetID] = true
		name := photo.Name
		update := func(done int) {
			if report != nil {
				report(Progress{Phase: "复制照片", Done: done, Total: len(photos), Name: name, Transferred: result.Transferred})
			}
		}
		update(i)
		err := read(ctx, photo.AssetID, func(originalName string, write func(io.Writer) error) error {
			if originalName == "" || originalName == "." || originalName == ".." || strings.ContainsAny(originalName, "/\x00") {
				return errors.New("照片图库未提供有效的原始文件名")
			}
			name = originalName
			target, err := copyTargetDirectory(dest, photo.Date, byDate)
			if err != nil {
				return err
			}
			final := filepath.Join(target, name)
			if clipboard {
				final, err = uniqueDestPath(target, name)
				if err != nil {
					return err
				}
			} else if _, err := os.Lstat(final); err == nil {
				result.Skipped++
				return nil
			} else if !os.IsNotExist(err) {
				return err
			}
			tmp, err := os.CreateTemp(target, ".lightdesk-copy-*")
			if err != nil {
				return err
			}
			defer os.Remove(tmp.Name())
			defer tmp.Close()
			writer := photoCopyWriter{Writer: tmp, advance: func(n int) {
				result.Transferred += int64(n)
				update(i)
			}}
			if err := write(&writer); err != nil {
				return err
			}
			if writer.bytes == 0 {
				return errors.New("照片图库返回了空文件")
			}
			if err := tmp.Sync(); err != nil {
				return err
			}
			if err := tmp.Close(); err != nil {
				return err
			}
			var modified time.Time
			if photo.Modified != 0 {
				modified = time.Unix(0, photo.Modified)
			}
			if err := publishCopy(ctx, tmp.Name(), final, modified, buf, func(int) {}); err != nil {
				if os.IsExist(err) {
					result.Skipped++
					return nil
				}
				return err
			}
			result.Copied++
			result.Bytes += writer.bytes
			if clipboard {
				paths = append(paths, final)
			}
			return nil
		})
		if ctx.Err() != nil {
			result.Cancelled = true
			break
		}
		if err != nil {
			result.Errors = append(result.Errors, name+"："+err.Error())
		}
		update(i + 1)
	}
	return result, paths, nil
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

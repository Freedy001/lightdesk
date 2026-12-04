package library

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"lightdesk/internal/platform"
)

type copyBatch struct {
	dest, localRoot   string
	byDate, clipboard bool
	local             bool
	report            func(Progress)

	result       CopyResult
	paths        []string
	buf          []byte
	passesByDir  map[string]int64
	settledBytes int64
}

type copyItem struct {
	batch *copyBatch
	photo Photo
	name  string
	index int
	total int
}

// runCopyPipeline owns validation, deduplication, cancellation and reporting.
// copyOriginal resolves the source-specific name and supplies the original bytes.
func runCopyPipeline[T any](ctx context.Context, batch copyBatch, items []T,
	identify func(T) (string, Photo, bool), copyOriginal func(*copyItem) error,
) (CopyResult, []string, error) {
	if batch.local {
		batch.result.Errors = []string{}
	}
	if len(items) == 0 {
		return batch.result, nil, errors.New("请先选择照片")
	}
	dest, err := resolveCopyDestination(batch.dest)
	if err != nil {
		return batch.result, nil, err
	}
	if batch.local && inside(batch.localRoot, dest) {
		return batch.result, nil, errors.New("请选择来源目录之外的目标，避免写入相机存储卡")
	}
	batch.dest = dest
	batch.buf = make([]byte, 1024*1024)
	batch.passesByDir = make(map[string]int64)
	seen := make(map[string]bool, len(items))
	for i, input := range items {
		if ctx.Err() != nil {
			batch.result.Cancelled = true
			break
		}
		id, photo, ok := identify(input)
		if seen[id] {
			continue
		}
		seen[id] = true
		item := copyItem{batch: &batch, photo: photo, name: photo.Name, index: i, total: len(items)}
		if !ok {
			batch.result.Errors = append(batch.result.Errors, "未知文件，请重新扫描")
			item.progress(i+1, 0)
			continue
		}
		if !batch.local {
			item.progress(i, 0)
		}
		err := copyOriginal(&item)
		if ctx.Err() != nil && (err != nil || !batch.local) {
			batch.result.Cancelled = true
			break
		}
		if err != nil {
			separator := "："
			if batch.local {
				separator = ": "
			}
			batch.result.Errors = append(batch.result.Errors, item.name+separator+err.Error())
		}
		if batch.local {
			batch.settledBytes += photo.Size
		}
		item.progress(i+1, 0)
	}
	return batch.result, batch.paths, nil
}

func (item *copyItem) progress(done int, bytes int64) {
	batch := item.batch
	if batch.local || batch.report != nil {
		batch.report(Progress{Phase: "复制照片", Done: done, Total: item.total, Name: item.name,
			BytesDone: batch.settledBytes + bytes, Transferred: batch.result.Transferred})
	}
}

// destination returns an empty path when an existing file was skipped.
func (item *copyItem) destination() (string, error) {
	batch := item.batch
	target, err := copyTargetDirectory(batch.dest, item.photo.Date, batch.byDate)
	if err != nil {
		return "", err
	}
	if batch.local && inside(batch.localRoot, target) {
		return "", errors.New("目标包含指向其他目录的符号链接")
	}
	if batch.clipboard {
		return uniqueDestPath(target, item.name)
	}
	final := filepath.Join(target, item.name)
	if _, err := os.Lstat(final); err == nil {
		batch.result.Skipped++
		return "", nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return final, nil
}

func (item *copyItem) publish(ctx context.Context, final, tempPattern string, modified time.Time,
	write func(io.Writer) (int64, error), advancePublish func(int),
) error {
	batch := item.batch
	tmp, err := os.CreateTemp(filepath.Dir(final), tempPattern)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	size, err := write(tmp)
	if err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := publishCopy(ctx, tmp.Name(), final, modified, batch.buf, advancePublish); err != nil {
		if os.IsExist(err) {
			batch.result.Skipped++
			return nil
		}
		return err
	}
	batch.result.Copied++
	batch.result.Bytes += size
	if batch.clipboard {
		batch.paths = append(batch.paths, final)
	}
	return nil
}

func (item *copyItem) copyLocal(ctx context.Context) error {
	final, err := item.destination()
	if err != nil || final == "" {
		return err
	}
	batch, photo := item.batch, item.photo
	src, err := source(batch.localRoot, photo)
	if err != nil {
		return err
	}
	defer src.Close()

	// FAT/exFAT may write each byte twice. Report logical progress over both passes.
	dir := filepath.Dir(final)
	var passes, written, logical int64
	advance := func(n int) {
		written += int64(n)
		next := min(photo.Size, written/passes)
		batch.result.Transferred += next - logical
		logical = next
		item.progress(item.index, logical)
	}
	return item.publish(ctx, final, ".a7c-copy-*", time.Unix(0, photo.Modified), func(dst io.Writer) (int64, error) {
		passes = batch.passesByDir[dir]
		if passes == 0 {
			passes = platform.CopyPasses(dir)
			batch.passesByDir[dir] = passes
		}
		total, err := writeLocalOriginal(ctx, dst, src, batch.buf, advance)
		if err == nil && total != photo.Size {
			err = errors.New("文件大小发生变化")
		}
		return total, err
	}, advance)
}

func writeLocalOriginal(ctx context.Context, dst io.Writer, src io.Reader, buf []byte, advance func(int)) (int64, error) {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			written, err := dst.Write(buf[:n])
			total += int64(written)
			if err != nil {
				return total, err
			}
			if written != n {
				return total, io.ErrShortWrite
			}
			advance(written)
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

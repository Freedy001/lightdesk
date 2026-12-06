package export

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"lightdesk/internal/platform"
)

// Progress reports incremental status for scanning or copying batches.
type Progress struct {
	Phase       string `json:"phase"`
	Done        int    `json:"done"`
	Total       int    `json:"total"`
	Name        string `json:"name"`
	BytesDone   int64
	Transferred int64
}

// Result aggregates outcomes of a batch copy or export operation.
type Result struct {
	Copied      int      `json:"copied"`
	Skipped     int      `json:"skipped"`
	Bytes       int64    `json:"bytes"`
	Errors      []string `json:"errors"`
	Cancelled   bool     `json:"cancelled"`
	Transferred int64
}

// ItemMeta holds the minimal source metadata needed by the copy pipeline.
type ItemMeta struct {
	Name     string
	Date     string
	Size     int64
	Modified int64
}

// Batch configures a single batch export execution.
type Batch struct {
	Dest      string
	LocalRoot string
	ByDate    bool
	Clipboard bool
	Local     bool
	Report    func(Progress)

	result       Result
	paths        []string
	buf          []byte
	passesByDir  map[string]int64
	settledBytes int64
}

// Item represents one deduplicated item currently being processed in a Batch.
type Item struct {
	batch *Batch
	meta  ItemMeta
	name  string
	index int
	total int
}

// Run owns destination validation, deduplication, cancellation, and progress reporting.
// copyOriginal resolves any source-specific filename and supplies the original bytes.
func Run[T any](ctx context.Context, batch Batch, items []T,
	identify func(T) (string, ItemMeta, bool), copyOriginal func(*Item) error,
) (Result, []string, error) {
	if batch.Local {
		batch.result.Errors = []string{}
	}
	if len(items) == 0 {
		return batch.result, nil, errors.New("请先选择照片")
	}
	dest, err := ResolveDestination(batch.Dest)
	if err != nil {
		return batch.result, nil, err
	}
	if batch.Local && PathInside(batch.LocalRoot, dest) {
		return batch.result, nil, errors.New("请选择来源目录之外的目标，避免写入相机存储卡")
	}
	batch.Dest = dest
	batch.buf = make([]byte, 1024*1024)
	batch.passesByDir = make(map[string]int64)
	seen := make(map[string]bool, len(items))
	for i, input := range items {
		if ctx.Err() != nil {
			batch.result.Cancelled = true
			break
		}
		id, meta, ok := identify(input)
		if seen[id] {
			continue
		}
		seen[id] = true
		item := Item{batch: &batch, meta: meta, name: meta.Name, index: i, total: len(items)}
		if !ok {
			batch.result.Errors = append(batch.result.Errors, "未知文件，请重新扫描")
			item.ReportProgress(i+1, 0)
			continue
		}
		if !batch.Local {
			item.ReportProgress(i, 0)
		}
		err := copyOriginal(&item)
		if ctx.Err() != nil && (err != nil || !batch.Local) {
			batch.result.Cancelled = true
			break
		}
		if err != nil {
			separator := "："
			if batch.Local {
				separator = ": "
			}
			batch.result.Errors = append(batch.result.Errors, item.name+separator+err.Error())
		}
		if batch.Local {
			batch.settledBytes += meta.Size
		}
		item.ReportProgress(i+1, 0)
	}
	return batch.result, batch.paths, nil
}

// Index returns the zero-based position of this item in the input slice.
func (item *Item) Index() int { return item.index }

// ReportProgress emits a progress snapshot for the current item.
func (item *Item) ReportProgress(done int, bytes int64) {
	batch := item.batch
	if batch.Local || batch.Report != nil {
		batch.Report(Progress{Phase: "复制照片", Done: done, Total: item.total, Name: item.name,
			BytesDone: batch.settledBytes + bytes, Transferred: batch.result.Transferred})
	}
}

// Destination resolves the final target path, returning an empty string when an existing file is skipped.
func (item *Item) Destination() (string, error) {
	batch := item.batch
	target, err := TargetDirectory(batch.Dest, item.meta.Date, batch.ByDate)
	if err != nil {
		return "", err
	}
	if batch.Local && PathInside(batch.LocalRoot, target) {
		return "", errors.New("目标包含指向其他目录的符号链接")
	}
	if batch.Clipboard {
		return UniqueDestPath(target, item.name)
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

// Publish writes via a temporary file in the destination directory and atomically publishes it to final.
func (item *Item) Publish(ctx context.Context, final, tempPattern string, modified time.Time,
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
	if err := Publish(ctx, tmp.Name(), final, modified, batch.buf, advancePublish); err != nil {
		if os.IsExist(err) {
			batch.result.Skipped++
			return nil
		}
		return err
	}
	batch.result.Copied++
	batch.result.Bytes += size
	if batch.Clipboard {
		batch.paths = append(batch.paths, final)
	}
	return nil
}

// CopyLocal streams a local source file opened by openSource into the destination directory.
func (item *Item) CopyLocal(ctx context.Context, openSource func() (*os.File, error)) error {
	final, err := item.Destination()
	if err != nil || final == "" {
		return err
	}
	batch, meta := item.batch, item.meta
	src, err := openSource()
	if err != nil {
		return err
	}
	defer src.Close()

	// FAT/exFAT may write each byte twice. Report logical progress over both passes.
	dir := filepath.Dir(final)
	var passes, written, logical int64
	advance := func(n int) {
		written += int64(n)
		next := min(meta.Size, written/passes)
		batch.result.Transferred += next - logical
		logical = next
		item.ReportProgress(item.index, logical)
	}
	return item.Publish(ctx, final, ".a7c-copy-*", time.Unix(0, meta.Modified), func(dst io.Writer) (int64, error) {
		passes = batch.passesByDir[dir]
		if passes == 0 {
			passes = platform.CopyPasses(dir)
			batch.passesByDir[dir] = passes
		}
		total, err := writeLocalOriginal(ctx, dst, src, batch.buf, advance)
		if err == nil && total != meta.Size {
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

package gdrive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"lightdesk/internal/sync"
)

func (p *Provider) DownloadFile(ctx context.Context, req sync.DownloadRequest) error {
	if req.DestPath == "" || req.RemoteID == "" || req.Size < 0 {
		return errors.New("Google Drive 下载参数无效")
	}
	dest, err := filepath.Abs(req.DestPath)
	if err != nil {
		return err
	}
	if _, busy := p.downloads.LoadOrStore(dest, struct{}{}); busy {
		return errors.New("此路径已有正在进行的 Google Drive 下载")
	}
	defer p.downloads.Delete(dest)
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	rel := req.RelPath
	if rel == "" {
		rel = filepath.Base(req.DestPath)
	}
	temp := filepath.Join(dir, ".lightdesk-dl-"+sync.RelPathHash(rel)+".part")
	file, err := openPartial(temp)
	if err != nil {
		return err
	}
	defer file.Close()
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if offset > req.Size || (req.Resume != nil && staleDownload(req)) {
		if err := resetPartial(file); err != nil {
			return err
		}
		offset = 0
	}
	sess := sync.TransferSession{
		PairID: req.PairID, RelPath: sync.NormalizeRelPath(req.RelPath), Direction: sync.DirectionDownload,
		TempPath: temp, FileSize: req.Size, FileMtime: req.ModTime.UnixNano(), ExpectedMD5: req.ExpectedMD5,
	}
	save := func(done int64) error {
		sess.Offset = done
		if req.SaveSession != nil {
			return req.SaveSession(sess)
		}
		return nil
	}
	if err := save(offset); err != nil {
		return err
	}
	if offset < req.Size || offset == 0 {
		done, err := p.fetchDownload(ctx, req, file, offset)
		if persistErr := save(done); err != nil || persistErr != nil {
			return errors.Join(err, persistErr)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if req.ExpectedMD5 != "" {
		actual, err := sync.FileMD5(temp)
		if err != nil {
			return err
		}
		if !strings.EqualFold(actual, req.ExpectedMD5) {
			if err := os.Remove(temp); err != nil {
				return err
			}
			return errors.Join(errors.New("Google Drive 下载文件的 MD5 校验失败"), save(0))
		}
	}
	if !req.ModTime.IsZero() {
		if err := os.Chtimes(temp, req.ModTime, req.ModTime); err != nil {
			return err
		}
	}
	if err := os.Rename(temp, dest); err != nil {
		return err
	}
	if req.OnProgress != nil {
		req.OnProgress(req.Size, req.Size)
	}
	return nil
}

func staleDownload(req sync.DownloadRequest) bool {
	previous := req.Resume
	return (previous.FileSize != 0 && previous.FileSize != req.Size) ||
		(previous.FileMtime != 0 && previous.FileMtime != req.ModTime.UnixNano()) ||
		(previous.ExpectedMD5 != "" && !strings.EqualFold(previous.ExpectedMD5, req.ExpectedMD5))
}

func openPartial(name string) (*os.File, error) {
	if f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600); !errors.Is(err, os.ErrExist) {
		return f, err
	}
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("Google Drive 下载临时路径不是普通文件")
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		f.Close()
		return nil, errors.New("Google Drive 下载临时文件已变更")
	}
	return f, nil
}

func resetPartial(file *os.File) error {
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err := file.Seek(0, io.SeekStart)
	return err
}

func (p *Provider) fetchDownload(ctx context.Context, req sync.DownloadRequest, file *os.File, offset int64) (int64, error) {
	headers := http.Header{"Accept-Encoding": {"identity"}}
	if offset > 0 {
		headers.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	link := endpoint(p.apiBase, "/files/"+url.PathEscape(req.RemoteID), url.Values{"alt": {"media"}})
	resp, err := p.do(ctx, http.MethodGet, link, headers, nil, false, true)
	if err != nil {
		return offset, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		if offset > 0 {
			if err := resetPartial(file); err != nil {
				return offset, err
			}
			offset = 0
		}
	case http.StatusPartialContent:
		if !validDownloadRange(resp.Header.Get("Content-Range"), offset, req.Size) {
			return offset, errors.New("Google Drive 返回无效的下载字节范围")
		}
	default:
		return offset, fmt.Errorf("Google Drive 下载返回意外的 HTTP %d", resp.StatusCode)
	}
	progress := downloadProgress{
		file: file, offset: offset, total: req.Size, onProgress: req.OnProgress, onTransferBytes: req.OnTransferBytes,
	}
	if req.OnProgress != nil {
		req.OnProgress(offset, req.Size)
	}
	written, err := io.Copy(&progress, io.LimitReader(resp.Body, req.Size-offset))
	done := offset + written
	if err != nil {
		return done, err
	}
	if done != req.Size {
		return done, io.ErrUnexpectedEOF
	}
	var extra [1]byte
	if n, err := io.ReadFull(resp.Body, extra[:]); n != 0 {
		return 0, errors.Join(errors.New("Google Drive 下载文件大于预期"), resetPartial(file))
	} else if !errors.Is(err, io.EOF) {
		return done, err
	}
	return done, nil
}

func validDownloadRange(value string, offset, size int64) bool {
	prefix := "bytes " + strconv.FormatInt(offset, 10) + "-"
	tail, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return false
	}
	end, total, ok := strings.Cut(tail, "/")
	return ok && end == strconv.FormatInt(size-1, 10) && total == strconv.FormatInt(size, 10)
}

type downloadProgress struct {
	file            *os.File
	offset, total   int64
	onProgress      sync.ProgressFunc
	onTransferBytes sync.TransferBytesFunc
}

func (w *downloadProgress) Write(data []byte) (int, error) {
	n, err := w.file.Write(data)
	w.offset += int64(n)
	if n > 0 && w.onTransferBytes != nil {
		w.onTransferBytes(int64(n), 0)
	}
	if w.onProgress != nil {
		w.onProgress(w.offset, w.total)
	}
	return n, err
}

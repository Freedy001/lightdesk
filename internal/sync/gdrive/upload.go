package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"lightdesk/internal/sync"
)

const (
	chunkAlignment = 256 << 10
	defaultChunk   = 8 << 20
)

func (p *Provider) UploadFile(ctx context.Context, req sync.UploadRequest) (sync.RemoteItem, error) {
	file, err := os.Open(req.LocalPath)
	if err != nil {
		return sync.RemoteItem{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return sync.RemoteItem{}, err
	}
	if !info.Mode().IsRegular() || info.Size() != req.Size {
		return sync.RemoteItem{}, errors.New("上传文件的大小与扫描记录不符")
	}
	if req.ModTime.IsZero() {
		req.ModTime = info.ModTime()
	}
	if req.Name == "" {
		req.Name = filepath.Base(req.LocalPath)
	}
	if req.MD5 == "" {
		req.MD5, err = sync.FileMD5(req.LocalPath)
		if err != nil {
			return sync.RemoteItem{}, err
		}
	}
	if req.ChunkSize <= 0 {
		req.ChunkSize = defaultChunk
	}
	chunk := max(chunkAlignment, req.ChunkSize/chunkAlignment*chunkAlignment)
	sess := sync.TransferSession{PairID: req.PairID, RelPath: sync.NormalizeRelPath(req.RelPath),
		Direction: sync.DirectionUpload, FileSize: req.Size, FileMtime: req.ModTime.UnixNano(), ExpectedMD5: req.MD5}
	save := func(offset int64) error {
		sess.Offset = offset
		if req.SaveSession != nil {
			if err := req.SaveSession(sess); err != nil {
				return err
			}
		}
		if req.OnProgress != nil {
			req.OnProgress(offset, req.Size)
		}
		return nil
	}
	finish := func(meta driveFile) (sync.RemoteItem, error) {
		if meta.ID == "" || meta.MD5Checksum == "" || !strings.EqualFold(meta.MD5Checksum, req.MD5) {
			return sync.RemoteItem{}, errors.New("Google Drive 上传结果的 MD5 校验失败")
		}
		item := meta.item()
		if req.ExistingID != "" && req.ParentID != "" && item.ParentID != "" && item.ParentID != req.ParentID {
			if err := p.moveFile(ctx, item.ID, item.ParentID, req.ParentID); err != nil {
				return sync.RemoteItem{}, err
			}
			item.ParentID = req.ParentID
		}
		item.RelPath = sess.RelPath
		if item.ParentID == "" {
			item.ParentID = req.ParentID
		}
		if req.OnProgress != nil {
			req.OnProgress(req.Size, req.Size)
		}
		return item, nil
	}

	if previous := req.Resume; previous != nil && previous.SessionURI != "" &&
		(previous.FileSize == 0 || previous.FileSize == req.Size) &&
		(previous.FileMtime == 0 || previous.FileMtime == sess.FileMtime) &&
		(previous.ExpectedMD5 == "" || strings.EqualFold(previous.ExpectedMD5, req.MD5)) {
		sess.SessionURI, sess.ExpiresAt = previous.SessionURI, previous.ExpiresAt
		offset, complete, err := p.uploadStatus(ctx, sess.SessionURI, req.Size)
		switch {
		case expiredUpload(err):
			sess.SessionURI = ""
		case err != nil:
			return sync.RemoteItem{}, err
		case complete != nil:
			return finish(*complete)
		default:
			if err := save(offset); err != nil {
				return sync.RemoteItem{}, err
			}
		}
	}

	failures, restarts := 0, 0
	for {
		if sess.SessionURI == "" {
			sess.SessionURI, err = p.startUpload(ctx, req)
			if req.ExistingID != "" && expiredUpload(err) {
				req.ExistingID = ""
				sess.SessionURI, err = p.startUpload(ctx, req)
			}
			if err != nil {
				return sync.RemoteItem{}, err
			}
			sess.ExpiresAt = time.Now().Add(7 * 24 * time.Hour).Unix()
			if err := save(0); err != nil {
				return sync.RemoteItem{}, err
			}
		}
		start := sess.Offset
		length := min(chunk, req.Size-start)
		contentRange := fmt.Sprintf("bytes %d-%d/%d", start, start+length-1, req.Size)
		if req.Size == 0 {
			contentRange = "bytes */0"
		} else if length <= 0 {
			return sync.RemoteItem{}, errors.New("Google Drive 尚未确认上传完成")
		}
		body := io.NewSectionReader(file, start, length)
		started := time.Now()
		offset, complete, err := p.uploadChunk(ctx, sess.SessionURI, contentRange, body, req.Size)
		if err != nil && retryableUpload(err) && failures < maxAttempts-1 {
			var status *driveError
			var retryAfter string
			if errors.As(err, &status) {
				retryAfter = status.retryAfter
			}
			if err := waitContext(ctx, retryDelay(failures, retryAfter)); err != nil {
				return sync.RemoteItem{}, err
			}
			failures++
			offset, complete, err = p.uploadStatus(ctx, sess.SessionURI, req.Size)
		}
		if expiredUpload(err) && restarts == 0 {
			restarts++
			sess.SessionURI = ""
			continue
		}
		if err != nil {
			return sync.RemoteItem{}, err
		}
		if req.OnTransferBytes != nil && offset > start {
			req.OnTransferBytes(min(length, offset-start), time.Since(started))
		}
		if complete != nil {
			return finish(*complete)
		}
		if offset > start {
			failures = 0
		} else {
			failures++
			if offset < start || failures >= maxAttempts {
				return sync.RemoteItem{}, errors.New("Google Drive 上传未确认任何新数据")
			}
		}
		if err := save(offset); err != nil {
			return sync.RemoteItem{}, err
		}
	}
}

func (p *Provider) startUpload(ctx context.Context, req sync.UploadRequest) (string, error) {
	props := appProperties(sync.RelPathHash(req.RelPath), req.OriginDevice)
	metadata := map[string]any{"name": req.Name, "modifiedTime": req.ModTime, "appProperties": props}
	method, resource := http.MethodPost, "/files"
	if req.ExistingID != "" {
		method, resource = http.MethodPatch, resource+"/"+url.PathEscape(req.ExistingID)
		metadata["trashed"] = false
	} else if req.ParentID != "" {
		metadata["parents"] = []string{req.ParentID}
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return "", err
	}
	headers := http.Header{
		"Content-Type": {"application/json"}, "X-Upload-Content-Type": {"application/octet-stream"},
		"X-Upload-Content-Length": {strconv.FormatInt(req.Size, 10)},
	}
	link := endpoint(p.uploadBase, resource, url.Values{"uploadType": {"resumable"}, "fields": {fileFields}})
	resp, err := p.do(ctx, method, link, headers, bytes.NewReader(data), false, true)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	if err != nil {
		return "", err
	}
	location, err := resp.Location()
	if err != nil || !p.validSessionURL(location) {
		return "", errors.New("Google Drive 未返回有效的断点续传地址")
	}
	return location.String(), nil
}

func (p *Provider) validSessionURL(location *url.URL) bool {
	if location == nil || location.User != nil || location.Fragment != "" {
		return false
	}
	for _, base := range []string{p.uploadBase, p.apiBase} {
		if origin, err := url.Parse(base); err == nil && origin.Scheme == location.Scheme && strings.EqualFold(origin.Host, location.Host) {
			return true
		}
	}
	return false
}

func (p *Provider) uploadStatus(ctx context.Context, uri string, size int64) (int64, *driveFile, error) {
	return p.uploadChunk(ctx, uri, fmt.Sprintf("bytes */%d", size), nil, size)
}

func (p *Provider) uploadChunk(ctx context.Context, uri, contentRange string, body *io.SectionReader, size int64) (int64, *driveFile, error) {
	location, err := url.Parse(uri)
	if err != nil || !p.validSessionURL(location) {
		return 0, nil, errors.New("Google Drive 断点续传地址无效")
	}
	headers := http.Header{"Content-Range": {contentRange}, "Content-Type": {"application/octet-stream"}}
	var content requestBody
	if body != nil {
		content = body
	}
	resp, err := p.do(ctx, http.MethodPut, uri, headers, content, true, true)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 308 {
		var meta driveFile
		if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
			return 0, nil, err
		}
		return size, &meta, nil
	}
	value := resp.Header.Get("Range")
	if value == "" {
		return 0, nil, nil
	}
	end, ok := strings.CutPrefix(value, "bytes=0-")
	last, err := strconv.ParseInt(end, 10, 64)
	if !ok || err != nil || last < 0 || last >= size {
		return 0, nil, errors.New("Google Drive 返回无效的已上传字节范围")
	}
	return last + 1, nil, nil
}

func expiredUpload(err error) bool {
	var status *driveError
	return errors.As(err, &status) && (status.status == http.StatusNotFound || status.status == http.StatusGone)
}

func retryableUpload(err error) bool {
	var status *driveError
	return errors.Is(err, errDriveNetwork) || errors.As(err, &status) && status.retryable()
}

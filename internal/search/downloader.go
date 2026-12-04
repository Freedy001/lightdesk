package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DownloadProgress reports real-time download, verification, or extraction progress.
type DownloadProgress struct {
	AssetID    string
	File       string
	BytesDone  int64
	BytesTotal int64
	SpeedBPS   float64
	Stage      string // "downloading", "verifying", "extracting", "done"
}

type downloadHTTPStatus int

func (s downloadHTTPStatus) Error() string { return fmt.Sprintf("下载服务返回 HTTP %d", int(s)) }

type modelDownload struct {
	repoModelFile
	url string
}

func DownloadCustomModel(ctx context.Context, client *http.Client, modelsDir, slot, modelInput string, mirror MirrorMode, customMirror, hfToken string, report func(DownloadProgress)) (LocalModelSpec, error) {
	input, token := strings.TrimSpace(modelInput), strings.TrimSpace(hfToken)
	if input == "" {
		return LocalModelSpec{}, errors.New("请输入模型仓库、文件路径或下载直链")
	}
	if mirror == MirrorHuggingFace && token == "" {
		return LocalModelSpec{}, errors.New(HFTokenRequiredMessage)
	}
	if modelsDir == "" || !validSlot(slot) {
		return LocalModelSpec{}, errors.New("无效的模型存储目录或槽位")
	}
	if client == nil {
		client = http.DefaultClient
	}

	files, source, repo, err := resolveModelDownloads(ctx, client, input, mirror, customMirror, token)
	if err != nil {
		return LocalModelSpec{}, modelDownloadError(mirror, err)
	}
	key := sha256.New()
	fmt.Fprintln(key, slot)
	for _, file := range files {
		fmt.Fprintln(key, file.url, file.sha, file.size)
	}
	stage, err := filepath.Abs(filepath.Join(modelsDir, ".lightdesk-downloads", hex.EncodeToString(key.Sum(nil))))
	if err != nil {
		return LocalModelSpec{}, err
	}
	if _, active := activeModelDownloads.LoadOrStore(stage, struct{}{}); active {
		return LocalModelSpec{}, errors.New("该模型正在下载")
	}
	defer activeModelDownloads.Delete(stage)
	if err := os.MkdirAll(stage, 0700); err != nil {
		return LocalModelSpec{}, err
	}
	var staged []stagedModelFile
	var done, remaining int64
	for _, file := range files {
		remaining += file.size
	}
	for i, file := range files {
		// Each file has an isolated partial, including repos with duplicate basenames.
		dest := filepath.Join(stage, strconv.Itoa(i), path.Base(file.name))
		remaining -= file.size
		onProgress := func(p DownloadProgress) {
			if report != nil {
				p.AssetID, p.File = slot, path.Base(file.name)
				p.BytesTotal = done + remaining + max(p.BytesTotal, p.BytesDone)
				p.BytesDone += done
				report(p)
			}
		}
		sha, err := downloadStagedModelFile(ctx, client, file, dest, token, onProgress)
		if err != nil {
			return LocalModelSpec{}, modelDownloadError(mirror, err)
		}
		info, err := os.Stat(dest)
		if err != nil {
			return LocalModelSpec{}, err
		}
		done += info.Size()
		staged = append(staged, stagedModelFile{file: dest, sha: sha})
	}
	spec, err := publishLocalModel(ctx, modelsDir, source, repo, staged)
	if err != nil {
		return LocalModelSpec{}, err
	}
	_ = os.RemoveAll(stage)
	if report != nil {
		report(DownloadProgress{AssetID: slot, BytesDone: done, BytesTotal: done, Stage: "done"})
	}
	return spec, nil
}

func downloadStagedModelFile(ctx context.Context, client *http.Client, file modelDownload, dest, token string, report func(DownloadProgress)) (string, error) {
	// A cancelled projector download leaves its already verified weights available for the retry.
	info, err := os.Lstat(dest)
	if err == nil && info.Mode().IsRegular() && info.Size() > 0 && (file.size == 0 || info.Size() == file.size) {
		report(DownloadProgress{Stage: "verifying", BytesDone: info.Size(), BytesTotal: info.Size()})
		sha, err := hashFileSHA256(ctx, dest)
		if err != nil {
			return "", err
		}
		if file.sha == "" || strings.EqualFold(sha, file.sha) {
			return sha, nil
		}
	}
	return DownloadFileWithHeaders(ctx, client, []string{file.url}, dest, file.sha, file.size, token, report)
}

// DownloadFile downloads from candidate urls into destPath using destPath+".part" for Range resume.
func DownloadFile(ctx context.Context, client *http.Client, urls []string, destPath, expectedSHA256 string, expectedSize int64, report func(DownloadProgress)) (string, error) {
	return DownloadFileWithHeaders(ctx, client, urls, destPath, expectedSHA256, expectedSize, "", report)
}

// DownloadFileWithHeaders adds a Bearer token to requests when supplied.
func DownloadFileWithHeaders(ctx context.Context, client *http.Client, urls []string, destPath, expectedSHA256 string, expectedSize int64, bearerToken string, report func(DownloadProgress)) (string, error) {
	if len(urls) == 0 {
		return "", errors.New("没有可用的下载地址")
	}
	if client == nil {
		client = &http.Client{Timeout: 0}
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return "", err
	}
	partPath := destPath + ".part"
	var lastErr error
	for i, rawURL := range urls {
		partPath = destPath + ".part"
		if i > 0 {
			partPath += "." + strconv.Itoa(i)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		err := downloadOneURL(ctx, client, rawURL, partPath, expectedSize, bearerToken, report)
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = err
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	if report != nil {
		var size int64
		if info, err := os.Stat(partPath); err == nil {
			size = info.Size()
		}
		report(DownloadProgress{File: filepath.Base(destPath), BytesDone: size, BytesTotal: max(size, expectedSize), Stage: "verifying"})
	}
	actual, err := hashFileSHA256(ctx, partPath)
	if err != nil {
		return "", err
	}
	if expectedSHA256 != "" && !strings.EqualFold(actual, expectedSHA256) {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("文件校验失败（%s）：SHA-256 不匹配", filepath.Base(destPath))
	}
	if err := os.Rename(partPath, destPath); err != nil {
		return "", err
	}
	return actual, nil
}

func downloadOneURL(ctx context.Context, client *http.Client, rawURL, partPath string, expectedSize int64, bearerToken string, report func(DownloadProgress)) error {
	var existing int64
	if info, err := os.Stat(partPath); err == nil && info.Mode().IsRegular() {
		existing = info.Size()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	setBearerToken(req, bearerToken)
	if existing > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()

	// Handle 416 Range Not Satisfiable by verifying if part file is already complete or restarting.
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && existing > 0 {
		total := expectedSize
		if value, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes */"); ok {
			if reported, err := strconv.ParseInt(value, 10, 64); err == nil && reported >= 0 {
				total = reported
			}
		}
		if total == existing && (expectedSize == 0 || expectedSize == total) {
			return nil
		}
		if err := os.Remove(partPath); err != nil {
			return err
		}
		return downloadOneURL(ctx, client, rawURL, partPath, expectedSize, bearerToken, report)
	}

	var flag int
	var offset int64
	var total int64
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if value := resp.Header.Get("Content-Range"); value != "" {
			rangePart, totalPart, ok := strings.Cut(strings.TrimPrefix(value, "bytes "), "/")
			if !ok || !strings.HasPrefix(value, "bytes ") || !strings.HasPrefix(rangePart, strconv.FormatInt(existing, 10)+"-") {
				return errors.New("下载服务返回了无效的续传范围")
			}
			total, _ = strconv.ParseInt(totalPart, 10, 64)
		}
		flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		offset = existing
		if total <= 0 {
			total = expectedSize
			if total <= 0 && resp.ContentLength > 0 {
				total = existing + resp.ContentLength
			}
		}
	case http.StatusOK:
		flag = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		offset = 0
		if resp.ContentLength > 0 {
			total = resp.ContentLength
		} else {
			total = expectedSize
		}
	default:
		return downloadHTTPStatus(resp.StatusCode)
	}

	out, err := os.OpenFile(partPath, flag, 0600)
	if err != nil {
		return err
	}
	defer out.Close()

	buf := make([]byte, 256<<10)
	done := offset
	started := time.Now()
	lastEmit := time.Time{}
	baseName := strings.TrimSuffix(filepath.Base(partPath), ".part")
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			now := time.Now()
			if report != nil && (lastEmit.IsZero() || now.Sub(lastEmit) >= 120*time.Millisecond) {
				elapsed := max(now.Sub(started).Seconds(), 0.05)
				speed := float64(done-offset) / elapsed
				report(DownloadProgress{
					File:       baseName,
					BytesDone:  done,
					BytesTotal: max(total, done),
					SpeedBPS:   speed,
					Stage:      "downloading",
				})
				lastEmit = now
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if done == 0 {
		return errors.New("下载服务返回了空文件")
	}
	if expectedSize > 0 && done != expectedSize || total > 0 && done != total {
		return fmt.Errorf("模型下载大小不符：已收到 %d 字节", done)
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if report != nil {
		report(DownloadProgress{
			File:       baseName,
			BytesDone:  done,
			BytesTotal: max(total, done),
			Stage:      "downloading",
		})
	}
	return nil
}

func setBearerToken(req *http.Request, token string) {
	if token = strings.TrimSpace(token); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
}

func copyWithContext(ctx context.Context, out io.Writer, in io.Reader) (int64, error) {
	buf := make([]byte, 256<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := in.Read(buf)
		if n > 0 {
			written, err := out.Write(buf[:n])
			total += int64(written)
			if err != nil {
				return total, err
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

func hashFileSHA256(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := copyWithContext(ctx, sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

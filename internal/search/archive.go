package search

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DownloadAndExtractRuntime downloads the prebuilt llama-server archive for archive.Target and extracts binaries.
func DownloadAndExtractRuntime(ctx context.Context, client *http.Client, runtimeRoot string, archive RuntimeArchive, mirror MirrorMode, customMirror string, report func(DownloadProgress)) (string, error) {
	targetDir := filepath.Join(runtimeRoot, archive.Tag, archive.Target)
	if serverPath, ok := FindInstalledRuntime(targetDir); ok {
		return serverPath, nil
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return "", err
	}
	archivePath := filepath.Join(targetDir, archive.ArchiveName)
	urls := ResolveRuntimeURLs(archive, mirror, customMirror)
	if _, err := DownloadFile(ctx, client, urls, archivePath, archive.SHA256, 0, func(p DownloadProgress) {
		if report != nil {
			p.AssetID = "runtime:" + archive.Target
			if p.BytesTotal == 0 {
				p.BytesTotal = archive.SizeBytes
			}
			report(p)
		}
	}); err != nil {
		return "", err
	}
	defer os.Remove(archivePath)

	if report != nil {
		report(DownloadProgress{AssetID: "runtime:" + archive.Target, File: archive.ArchiveName, Stage: "extracting"})
	}
	var err error
	if strings.HasSuffix(strings.ToLower(archive.ArchiveName), ".zip") {
		err = extractRuntimeZip(archivePath, targetDir)
	} else {
		err = extractRuntimeTarGz(archivePath, targetDir)
	}
	if err != nil {
		return "", fmt.Errorf("解压运行时失败：%w", err)
	}
	serverPath, ok := FindInstalledRuntime(targetDir)
	if !ok {
		return "", errors.New("运行时压缩包中缺少 llama-server 可执行文件")
	}
	if report != nil {
		report(DownloadProgress{AssetID: "runtime:" + archive.Target, File: archive.ArchiveName, Stage: "done"})
	}
	return serverPath, nil
}

func isRuntimePayloadFile(name string) bool {
	base := filepath.Base(name)
	lower := strings.ToLower(base)
	if lower == "llama-server" || lower == "llama-server.exe" {
		return true
	}
	if strings.HasSuffix(lower, ".dylib") || strings.HasSuffix(lower, ".dll") || strings.HasSuffix(lower, ".metal") || strings.HasSuffix(lower, ".metallib") {
		return true
	}
	if strings.Contains(lower, ".so") && (strings.HasSuffix(lower, ".so") || strings.Contains(lower, ".so.")) {
		return true
	}
	return false
}

func extractRuntimeTarGz(archivePath, targetDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeSymlink {
			continue
		}
		if !isRuntimePayloadFile(hdr.Name) {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
			continue
		}
		dest := filepath.Join(targetDir, base)
		if hdr.Typeflag == tar.TypeSymlink {
			linkTarget := filepath.Base(hdr.Linkname)
			if linkTarget == "" || linkTarget == "." || linkTarget == ".." {
				continue
			}
			_ = os.Remove(dest)
			if err := os.Symlink(linkTarget, dest); err != nil {
				return err
			}
			continue
		}
		mode := os.FileMode(0644)
		if strings.HasPrefix(strings.ToLower(base), "llama-server") || hdr.Mode&0111 != 0 {
			mode = 0755
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, tr)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
}

func extractRuntimeZip(archivePath, targetDir string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || !isRuntimePayloadFile(zf.Name) {
			continue
		}
		base := filepath.Base(zf.Name)
		if base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
			continue
		}
		dest := filepath.Join(targetDir, base)
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if runtime.GOOS != "windows" && strings.HasPrefix(strings.ToLower(base), "llama-server") {
			mode = 0755
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

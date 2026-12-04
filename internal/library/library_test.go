package library

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (*Library, Result, string) {
	t.Helper()
	root := t.TempDir()
	var b bytes.Buffer
	if e := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "DSC00001.JPG"), b.Bytes(), 0644); e != nil {
		t.Fatal(e)
	}
	l := New(t.TempDir())
	r, e := l.Scan(context.Background(), root, func(Progress) {})
	if e != nil || len(r.Photos) != 1 {
		t.Fatalf("scan: %+v %v", r, e)
	}
	return l, r, t.TempDir()
}
func TestCopyPreservesBytesAndNeverOverwrites(t *testing.T) {
	l, r, d := fixture(t)
	p := r.Photos[0]
	got, e := l.Copy(context.Background(), []string{p.ID, p.ID}, d, true, func(Progress) {})
	if e != nil || got.Copied != 1 || len(got.Errors) > 0 {
		t.Fatalf("copy: %+v %v", got, e)
	}
	dst := filepath.Join(d, p.Date, p.Name)
	a, _ := os.ReadFile(p.Path)
	b, _ := os.ReadFile(dst)
	if !bytes.Equal(a, b) {
		t.Fatal("copy changed bytes")
	}
	if e := os.WriteFile(dst, []byte("existing"), 0644); e != nil {
		t.Fatal(e)
	}
	got, e = l.Copy(context.Background(), []string{p.ID}, d, true, func(Progress) {})
	if e != nil || got.Skipped != 1 {
		t.Fatalf("collision: %+v %v", got, e)
	}
	b, _ = os.ReadFile(dst)
	if string(b) != "existing" {
		t.Fatal("overwrote destination")
	}
}
func TestCopyRejectsSourceAndEscapingSymlink(t *testing.T) {
	l, r, d := fixture(t)
	p := r.Photos[0]
	if _, e := l.Copy(context.Background(), []string{p.ID}, r.Root, true, func(Progress) {}); e == nil {
		t.Fatal("allowed writing source")
	}
	if e := os.Symlink(t.TempDir(), filepath.Join(d, p.Date)); e != nil {
		t.Fatal(e)
	}
	got, e := l.Copy(context.Background(), []string{p.ID}, d, true, func(Progress) {})
	if e != nil || len(got.Errors) != 1 || got.Copied != 0 {
		t.Fatalf("symlink escape: %+v %v", got, e)
	}
}
func TestCancellationAndStaleSource(t *testing.T) {
	l, r, d := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := l.Scan(ctx, r.Root, func(Progress) {}); e == nil {
		t.Fatal("cancelled scan succeeded")
	}
	got, e := l.Copy(ctx, []string{r.Photos[0].ID}, d, false, func(Progress) {})
	if e != nil || !got.Cancelled || got.Copied != 0 {
		t.Fatalf("cancel copy: %+v %v", got, e)
	}
	if e := os.WriteFile(r.Photos[0].Path, []byte("changed"), 0644); e != nil {
		t.Fatal(e)
	}
	got, e = l.Copy(context.Background(), []string{r.Photos[0].ID}, d, false, func(Progress) {})
	if e != nil || len(got.Errors) != 1 {
		t.Fatalf("stale source: %+v %v", got, e)
	}
}
func TestPreviewAndUnknownID(t *testing.T) {
	l, r, _ := fixture(t)
	data, err := previewBytes(l, r.Photos[0].ID)
	if err != nil || len(data) == 0 {
		t.Fatalf("preview: %v", err)
	}
	if _, err := l.OpenPreview(context.Background(), "../../etc/passwd"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown preview: %v", err)
	}
}
func TestEXIFDateOverridesModified(t *testing.T) {
	tool := Exiftool()
	if tool == "" {
		t.Skip("ExifTool not installed")
	}
	l, r, _ := fixture(t)
	p := r.Photos[0]
	if out, e := exec.Command(tool, "-overwrite_original", "-DateTimeOriginal=2020:04:05 12:34:56", p.Path).CombinedOutput(); e != nil {
		t.Fatalf("fixture metadata: %s %v", out, e)
	}
	r, e := l.Scan(context.Background(), r.Root, func(Progress) {})
	if e != nil || r.Photos[0].Date != "2020-04-05" || r.Photos[0].DateSource != "EXIF 拍摄时间" {
		t.Fatalf("wrong EXIF grouping: %+v %v", r, e)
	}
}
func TestConnectedA7CReadOnly(t *testing.T) {
	root := os.Getenv("A7C_TEST_SOURCE")
	if root == "" {
		t.Skip("set A7C_TEST_SOURCE for read-only camera validation")
	}
	l := New(t.TempDir())
	r, e := l.Scan(context.Background(), root, func(Progress) {})
	if e != nil || len(r.Photos) == 0 {
		t.Fatalf("camera scan: %d %v", len(r.Photos), e)
	}
	days := map[string]int{}
	for _, p := range r.Photos {
		days[p.Date]++
	}
	t.Logf("camera: %d photos; days=%v; warnings=%v", len(r.Photos), days, r.Warnings)
	p := r.Photos[0]
	data, e := previewBytes(l, p.ID)
	if e != nil {
		t.Fatalf("RAW preview: %v", e)
	}
	if _, e = jpeg.Decode(bytes.NewReader(data)); e != nil {
		t.Fatal(e)
	}
	t.Logf("RAW JPEG preview: %s, %d bytes", p.Name, len(data))
}

func previewBytes(l *Library, id string) ([]byte, error) {
	f, err := l.OpenPreview(context.Background(), id)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func TestCopyReportsBytesAndCancelsMidFile(t *testing.T) {
	l, scan, destination := fixture(t)
	p := scan.Photos[0]
	f, err := os.OpenFile(p.Path, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(6 << 20)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	scan, err = l.Scan(context.Background(), scan.Root, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var reported int64
	result, err := l.Copy(ctx, []string{scan.Photos[0].ID}, destination, false, func(p Progress) {
		if p.BytesDone > 0 && p.Done == 0 {
			reported = p.Transferred
			cancel()
		}
	})
	if err != nil || !result.Cancelled || result.Copied != 0 || reported <= 0 {
		t.Fatalf("mid-file cancellation failed: %+v, bytes %d, %v", result, reported, err)
	}
	entries, err := os.ReadDir(destination)
	if err != nil || len(entries) != 0 {
		t.Fatalf("canceled copy left files behind: %v, %v", entries, err)
	}
}

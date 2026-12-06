package library

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"lightdesk/internal/library/media"
)

func TestEmbeddedPreviewBoundsAndCache(t *testing.T) {
	var jpg bytes.Buffer
	jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 12, 18)), nil)
	path := filepath.Join(t.TempDir(), "test.ARW")
	prefix := bytes.Repeat([]byte{0}, 128)
	data := append(prefix, jpg.Bytes()...)
	os.WriteFile(path, data, 0644)
	path, _ = filepath.EvalSymlinks(path)
	st, _ := os.Stat(path)
	p := Photo{ID: "test-preview", Path: path, Kind: "RAW", Size: st.Size(), Modified: st.ModTime().UnixNano(), PreviewStart: 128, PreviewLength: int64(jpg.Len()), Orientation: 6}
	got, e := media.ReadEmbeddedPreview(p.Path, p.Size, p.PreviewStart, p.PreviewLength)
	if e != nil || !bytes.Equal(got, jpg.Bytes()) {
		t.Fatalf("direct read: %v", e)
	}
	for _, bad := range []Photo{{Path: path, Size: p.Size, PreviewStart: 128, PreviewLength: 1 << 40}, {Path: path, Size: p.Size, PreviewStart: 1 << 62, PreviewLength: 300}, {Path: path, Size: p.Size, PreviewStart: 1, PreviewLength: 20}} {
		if _, e = media.ReadEmbeddedPreview(bad.Path, bad.Size, bad.PreviewStart, bad.PreviewLength); e == nil {
			t.Fatal("accepted invalid embedded JPEG range")
		}
	}
	l := New(t.TempDir())
	l.root = filepath.Dir(path)
	l.photos[p.ID] = p
	flat := []byte("old flat preview")
	if err := os.WriteFile(filepath.Join(l.cache, p.ID+".jpg"), flat, 0600); err != nil {
		t.Fatal(err)
	}
	first, err := previewBytes(l, p.ID)
	if err != nil {
		t.Fatalf("initial preview: %v", err)
	}
	saved, err := os.ReadFile(filepath.Join(l.cache, "images", p.ID+".jpg"))
	if err != nil || bytes.Equal(first, flat) || !bytes.Equal(saved, first) {
		t.Fatalf("preview was not generated in the image cache: %v", err)
	}
	// A warm cache must not reopen the camera or wait for extraction workers.
	os.Remove(path)
	l.previewSlots <- struct{}{}
	l.previewSlots <- struct{}{}
	done := make(chan error, 1)
	go func() {
		cached, err := previewBytes(l, p.ID)
		if err == nil && !bytes.Equal(cached, first) {
			err = errors.New("warm cache changed the image")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Error("warm cache waited for extraction workers")
	}
	<-l.previewSlots
	<-l.previewSlots
}
func TestConnectedPreviewPerformance(t *testing.T) {
	root := os.Getenv("A7C_TEST_SOURCE")
	if root == "" {
		t.Skip("set A7C_TEST_SOURCE for read-only camera performance validation")
	}
	l := New(t.TempDir())
	r, e := l.Scan(context.Background(), root, func(Progress) {})
	if e != nil {
		t.Fatal(e)
	}
	var samples []Photo
	for _, p := range r.Photos {
		if filepath.Ext(p.Path) == ".ARW" && p.PreviewStart > 0 {
			samples = append(samples, p)
			if len(samples) == 12 {
				break
			}
		}
	}
	if len(samples) == 0 {
		t.Fatal("no direct-read ARW preview ranges")
	}
	// Independently compare the direct byte range with ExifTool on a real ARW.
	tool := Exiftool()
	baseline := time.Now()
	original, e := exec.Command(tool, "-b", "-PreviewImage", "--", samples[0].Path).Output()
	externalElapsed := time.Since(baseline)
	if e != nil {
		t.Fatal(e)
	}
	directStart := time.Now()
	direct, e := media.ReadEmbeddedPreview(samples[0].Path, samples[0].Size, samples[0].PreviewStart, samples[0].PreviewLength)
	directElapsed := time.Since(directStart)
	if e != nil || !bytes.Equal(original, direct) {
		t.Fatalf("direct preview differs from ExifTool: %v", e)
	}
	run := func() time.Duration {
		start := time.Now()
		var wg sync.WaitGroup
		for _, p := range samples {
			wg.Add(1)
			go func(p Photo) {
				defer wg.Done()
				if _, err := previewBytes(l, p.ID); err != nil {
					t.Errorf("preview %s: %v", p.Name, err)
				}
			}(p)
		}
		wg.Wait()
		return time.Since(start)
	}
	cold, warm := run(), run()
	t.Logf("real ARW: ExifTool extraction %v; direct range %v; %d previews cold %v, warm %v", externalElapsed, directElapsed, len(samples), cold, warm)
}

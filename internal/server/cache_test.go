package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"lightdesk/internal/server/platform"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIncrementalScanReusesOnlyUnchangedPhotos(t *testing.T) {
	if Exiftool() == "" {
		t.Skip("ExifTool not installed")
	}
	l, before, _ := fixture(t)
	ctx := context.Background()
	file := before.Photos[0]
	data, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	addedPath := filepath.Join(before.Root, "added.JPG")
	if err := os.WriteFile(addedPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	// Restart the library so a hit requires the on-disk index.
	l = New(l.cache)
	after, err := l.Scan(ctx, before.Root, func(Progress) {})
	if err != nil || after.CacheHits != 1 || after.MetadataReads != 1 || len(after.Photos) != 2 {
		t.Fatalf("after adding: %v, hits %d, reads %d, photos %d", err, after.CacheHits, after.MetadataReads, len(after.Photos))
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(file.Path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(addedPath); err != nil {
		t.Fatal(err)
	}
	after, err = l.Scan(ctx, before.Root, func(Progress) {})
	if err != nil || after.CacheHits != 0 || after.MetadataReads != 1 || len(after.Photos) != 1 {
		t.Fatalf("after editing and deleting: %v, hits %d, reads %d, photos %d", err, after.CacheHits, after.MetadataReads, len(after.Photos))
	}
	db, err := l.openCache(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM photo_metadata").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("removed photo persisted in index: %d rows, %v", rows, err)
	}
}

func TestScanIgnoresPreviouslyIndexedAppleDouble(t *testing.T) {
	l, before, _ := fixture(t)
	ctx := context.Background()
	photo := before.Photos[0]
	sidecar := photo
	sidecar.ID = "legacy-sidecar"
	sidecar.Name = "._" + photo.Name
	sidecar.Path = filepath.Join(before.Root, sidecar.Name)
	sidecar.relativePath = sidecar.Name
	sidecar.Size = 4096
	if err := os.WriteFile(sidecar.Path, make([]byte, sidecar.Size), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(sidecar.Path)
	if err != nil {
		t.Fatal(err)
	}
	sidecar.Modified = info.ModTime().UnixNano()
	rootInfo, err := os.Stat(before.Root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := l.openCache(ctx)
	if err != nil {
		t.Fatal(err)
	}
	scope := platform.SourceIdentity(before.Root, rootInfo)
	err = saveMetadata(ctx, db, scope, []Photo{photo, sidecar}, map[string]bool{photo.ID: true, sidecar.ID: true}, true, time.Now())
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	var published []Photo
	after, err := New(l.cache).ScanWithUpdates(ctx, before.Root, func(Progress) {}, func(update ScanUpdate) {
		published = append(published, update.Photos...)
	})
	if err != nil || after.CacheHits != 1 || len(after.Photos) != 1 || after.Photos[0].ID != photo.ID {
		t.Fatalf("scan with a cached AppleDouble: photos=%v, hits=%d, error=%v", after.Photos, after.CacheHits, err)
	}
	if len(published) != 1 || published[0].ID != photo.ID {
		t.Fatalf("published photos: %v", published)
	}
}

func TestCacheExpirationRemovesOldRowsAndPreviews(t *testing.T) {
	l, scan, _ := fixture(t)
	ctx := context.Background()
	db, err := l.openCache(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	expired, kept := now.AddDate(0, 0, -12), now.AddDate(0, 0, -2)
	rows := []struct {
		scope string
		stamp time.Time
	}{{"expired", expired}, {"kept", kept}}
	for _, row := range rows {
		if err := saveMetadata(ctx, db, row.scope, scan.Photos, map[string]bool{scan.Photos[0].ID: true}, true, row.stamp); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	images := filepath.Join(l.cache, "images")
	if err := os.Mkdir(images, 0700); err != nil {
		t.Fatal(err)
	}
	flat := filepath.Join(l.cache, strings.Repeat("a", 64)+".jpg")
	if err := os.WriteFile(flat, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(flat, expired, expired); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{strings.Repeat("a", 64) + ".jpg", "preview-123.jpg", strings.Repeat("b", 64) + ".jpg", "unrelated.jpg"} {
		path := filepath.Join(images, name)
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := expired
		if i == 2 {
			stamp = kept
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := New(l.cache).PruneCache(ctx, now.AddDate(0, 0, -7)); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{strings.Repeat("a", 64) + ".jpg", "preview-123.jpg", strings.Repeat("b", 64) + ".jpg", "unrelated.jpg"} {
		_, err := os.Stat(filepath.Join(images, name))
		if i < 2 && !errors.Is(err, os.ErrNotExist) || i >= 2 && err != nil {
			t.Errorf("unexpected retention of %q: %v", name, err)
		}
	}
	if _, err := os.Stat(flat); err != nil {
		t.Fatalf("image cleanup touched the database directory: %v", err)
	}
	db, err = l.openCache(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var old, fresh int
	_ = db.QueryRow("SELECT count(*) FROM photo_metadata WHERE source='expired'").Scan(&old)
	_ = db.QueryRow("SELECT count(*) FROM photo_metadata WHERE source='kept'").Scan(&fresh)
	if old != 0 || fresh != 1 {
		t.Fatalf("cache rows after expiry: expired %d, fresh %d", old, fresh)
	}
}

func TestPartialScanIsPreviewableAndCancellationKeepsCommittedLibrary(t *testing.T) {
	l, baseline, dest := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	source := t.TempDir()
	data, err := os.ReadFile(baseline.Photos[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 32 {
		path := filepath.Join(source, fmt.Sprintf("photo-%02d.JPG", i))
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var partialID string
	var discovered bool
	_, err = l.ScanWithUpdates(ctx, source, func(Progress) {}, func(update ScanUpdate) {
		if update.Total != 32 {
			t.Fatalf("discovered total = %d", update.Total)
		}
		batch := update.Photos
		if len(batch) == 0 {
			discovered = true
			return
		}
		if !discovered {
			t.Fatal("first photos arrived before the discovery notice")
		}
		if len(batch) != firstMetadataBatch {
			t.Fatalf("first batch contained %d photos", len(batch))
		}
		partialID = batch[0].ID
		f, err := l.OpenPreview(ctx, partialID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil || string(got) != string(data) {
			t.Fatalf("preview before scan completion: %v", err)
		}
		cancel()
	})
	if !errors.Is(err, context.Canceled) || partialID == "" {
		t.Fatalf("partial scan error: %v, preview id %q", err, partialID)
	}
	if _, err := l.OpenPreview(context.Background(), partialID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled preview remained registered: %v", err)
	}
	result, err := l.Copy(context.Background(), []string{baseline.Photos[0].ID}, dest, false, func(Progress) {})
	if err != nil || result.Copied != 1 {
		t.Fatalf("could not copy from the committed library: %+v, %v", result, err)
	}
}

func TestConnectedA7CIncremental(t *testing.T) {
	root := os.Getenv("A7C_TEST_SOURCE")
	if root == "" || Exiftool() == "" {
		t.Skip("set A7C_TEST_SOURCE and install ExifTool for an actual card test")
	}
	cache := t.TempDir()
	ctx := context.Background()
	var firstBatchTime time.Duration
	start := time.Now()
	cold, err := New(cache).ScanWithUpdates(ctx, root, func(Progress) {}, func(update ScanUpdate) {
		if len(update.Photos) > metadataBatch {
			t.Fatalf("metadata batch has %d photos", len(update.Photos))
		}
		if firstBatchTime == 0 && len(update.Photos) > 0 {
			firstBatchTime = time.Since(start)
		}
	})
	coldTime := time.Since(start)
	if err != nil || cold.MetadataReads == 0 || firstBatchTime == 0 {
		t.Fatalf("cold scan: %v, %d metadata reads, first batch %v", err, cold.MetadataReads, firstBatchTime)
	}
	start = time.Now()
	warm, err := New(cache).Scan(ctx, root, func(Progress) {})
	warmTime := time.Since(start)
	if err != nil || warm.CacheHits != len(cold.Photos) || warm.MetadataReads != 0 {
		t.Fatalf("warm scan: %v, %d/%d hits, %d reads, warnings %v", err, warm.CacheHits, len(cold.Photos), warm.MetadataReads, warm.Warnings)
	}
	t.Logf("%d photos: first batch %v, cold %v, repeated %v; %d EXIF reads on repeat",
		len(cold.Photos), firstBatchTime, coldTime, warmTime, warm.MetadataReads)
}

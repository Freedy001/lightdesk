package library

import (
	"context"
	"io"
	"slices"
	"testing"

	"lightdesk/internal/library/export"
	"lightdesk/internal/platform"
)

func TestCopyPipelineProgressAndDeduplication(t *testing.T) {
	lib, scan, dest := fixture(t)
	photo := scan.Photos[0]
	var settled []Progress
	local, err := lib.Copy(t.Context(), []string{photo.ID, photo.ID, "missing", "missing"}, dest, false, func(p Progress) {
		if p.Done > 0 {
			settled = append(settled, p)
		}
	})
	if err != nil || local.Copied != 1 || local.Bytes != photo.Size || local.Transferred != photo.Size ||
		!slices.Equal(local.Errors, []string{"未知文件，请重新扫描"}) {
		t.Fatalf("local result = %+v, err = %v", local, err)
	}
	wantLocal := []Progress{
		{Phase: "复制照片", Done: 1, Total: 4, Name: photo.Name, BytesDone: photo.Size, Transferred: photo.Size},
		{Phase: "复制照片", Done: 3, Total: 4, BytesDone: photo.Size, Transferred: photo.Size},
	}
	if !slices.Equal(settled, wantLocal) {
		t.Fatalf("local progress: got %+v, want %+v", settled, wantLocal)
	}

	const assetID = "first"
	assets := []Photo{{AssetID: assetID, Name: "display.jpg"}, {AssetID: assetID}, {AssetID: "invalid", Name: "invalid.jpg"}}
	read := func(_ context.Context, id string, receive platform.ReceivePhotoOriginal) error {
		name := "original.jpg"
		if id == "invalid" {
			name = "../invalid.jpg"
		}
		return receive(name, func(w io.Writer) error {
			_, err := io.WriteString(w, id)
			return err
		})
	}
	var progress []Progress
	system, _, err := export.CopySystemPhotosWithReader(t.Context(), toExportSystemPhotos(assets), t.TempDir(), false, false, func(p Progress) {
		progress = append(progress, p)
	}, read)
	n := int64(len(assetID))
	if err != nil || system.Copied != 1 || system.Bytes != n || system.Transferred != n ||
		!slices.Equal(system.Errors, []string{"invalid.jpg：照片图库未提供有效的原始文件名"}) {
		t.Fatalf("system result = %+v, err = %v", system, err)
	}
	wantSystem := []Progress{
		{Phase: "复制照片", Done: 0, Total: 3, Name: "display.jpg"},
		{Phase: "复制照片", Done: 0, Total: 3, Name: "original.jpg", Transferred: n},
		{Phase: "复制照片", Done: 1, Total: 3, Name: "original.jpg", Transferred: n},
		{Phase: "复制照片", Done: 2, Total: 3, Name: "invalid.jpg", Transferred: n},
		{Phase: "复制照片", Done: 3, Total: 3, Name: "invalid.jpg", Transferred: n},
	}
	if !slices.Equal(progress, wantSystem) {
		t.Fatalf("system progress: got %+v, want %+v", progress, wantSystem)
	}
}

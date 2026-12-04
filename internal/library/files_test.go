package library

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func tempTrash(t *testing.T) func(string) (string, error) {
	t.Helper()
	trashDir := t.TempDir()
	seq := 0
	return func(path string) (string, error) {
		seq++
		dst := filepath.Join(trashDir, fmt.Sprintf("%d_%s", seq, filepath.Base(path)))
		if err := os.Rename(path, dst); err != nil {
			return "", err
		}
		return dst, nil
	}
}

func TestImportFilesCollisionAndDelete(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	sub := filepath.Join(root, "Trip")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	jpgData := jpegThumbnailFixture(t)
	src1 := filepath.Join(external, "a.jpg")
	src2 := filepath.Join(external, "b.jpg")
	txt := filepath.Join(external, "notes.txt")
	if err := os.WriteFile(src1, jpgData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src2, jpgData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txt, []byte("ignore"), 0600); err != nil {
		t.Fatal(err)
	}

	lib := New(cache)
	lib.TrashFile = tempTrash(t)
	if _, err := lib.Scan(t.Context(), root, func(Progress) {}); err != nil {
		t.Fatal(err)
	}

	// Reject importing into a folder outside the scanned library root.
	if _, err := lib.ImportFiles(t.Context(), external, []string{src1}); err == nil {
		t.Fatal("expected error when importing outside library root")
	}

	// Import 2 JPEGs + 1 unsupported text file.
	res, err := lib.ImportFiles(t.Context(), sub, []string{src1, src2, txt})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 2 || res.Skipped != 1 {
		t.Fatalf("import result = %d added, %d skipped, errs=%v", len(res.Added), res.Skipped, res.Errors)
	}

	// Importing a.jpg again into the same folder creates a unique "a 2.jpg" without clobbering.
	dup, err := lib.ImportFiles(t.Context(), sub, []string{src1})
	if err != nil {
		t.Fatal(err)
	}
	if len(dup.Added) != 1 || dup.Added[0].Name != "a 2.jpg" {
		t.Fatalf("duplicate import = %+v, want a 2.jpg", dup.Added)
	}

	// Import raw clipboard bytes.
	pasted, err := lib.ImportImageBytes(t.Context(), sub, jpgData, "clipboard_shot", ".jpg")
	if err != nil || len(pasted.Added) != 1 {
		t.Fatalf("ImportImageBytes = %+v, err=%v", pasted, err)
	}

	// Delete two photos and verify removal, then restore them from Trash.
	delIDs := []string{res.Added[0].ID, dup.Added[0].ID}
	delRes, err := lib.Delete(t.Context(), delIDs)
	if err != nil {
		t.Fatal(err)
	}
	if len(delRes.Deleted) != 2 || len(delRes.Trashed) != 2 || len(delRes.Errors) != 0 {
		t.Fatalf("delete result = %+v", delRes)
	}
	for _, p := range []string{res.Added[0].Path, dup.Added[0].Path} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("deleted file %s still exists: %v", p, err)
		}
	}
	if _, err := lib.OpenPreview(t.Context(), delIDs[0]); err == nil {
		t.Fatal("deleted photo should no longer be registered in Library")
	}

	restoreRes, err := lib.RestorePhotos(t.Context(), delRes.Trashed)
	if err != nil || len(restoreRes.Restored) != 2 {
		t.Fatalf("RestorePhotos = %+v, err=%v", restoreRes, err)
	}
	for _, p := range restoreRes.Restored {
		if _, err := os.Stat(p.Path); err != nil {
			t.Fatalf("restored file %s missing: %v", p.Path, err)
		}
	}
}

func TestCreateFolderMoveAndCopyToFolder(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	srcDir := filepath.Join(root, "Source")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	jpgData := jpegThumbnailFixture(t)
	p1 := filepath.Join(srcDir, "one.jpg")
	p2 := filepath.Join(srcDir, "two.jpg")
	if err := os.WriteFile(p1, jpgData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, jpgData, 0600); err != nil {
		t.Fatal(err)
	}

	lib := New(cache)
	lib.TrashFile = tempTrash(t)
	scanRes, err := lib.Scan(t.Context(), root, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(scanRes.Photos) != 2 {
		t.Fatalf("scanned %d photos, want 2", len(scanRes.Photos))
	}

	// Invalid folder names must be rejected.
	for _, bad := range []string{"", ".", "..", ".hidden", "a/b"} {
		if _, err := lib.CreateFolder(root, bad); err == nil {
			t.Fatalf("CreateFolder(%q) unexpectedly succeeded", bad)
		}
	}
	targetDir, err := lib.CreateFolder(root, "BestShots")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.CreateFolder(root, "BestShots"); err == nil {
		t.Fatal("duplicate CreateFolder should fail")
	}

	// Move photo 0 into BestShots.
	moveRes, err := lib.MoveFiles(t.Context(), []string{scanRes.Photos[0].ID}, targetDir)
	if err != nil || len(moveRes.Moved) != 1 {
		t.Fatalf("MoveFiles = %+v, err=%v", moveRes, err)
	}
	if _, err := os.Stat(scanRes.Photos[0].Path); !os.IsNotExist(err) {
		t.Fatalf("original moved file still exists at %s", scanRes.Photos[0].Path)
	}
	if _, err := os.Stat(moveRes.Moved[0].Photo.Path); err != nil {
		t.Fatalf("moved file missing at %s: %v", moveRes.Moved[0].Photo.Path, err)
	}

	// Copy photo 1 into BestShots (original must remain).
	copyRes, err := lib.CopyToFolder(t.Context(), []string{scanRes.Photos[1].ID}, targetDir)
	if err != nil || len(copyRes.Added) != 1 {
		t.Fatalf("CopyToFolder = %+v, err=%v", copyRes, err)
	}
	if _, err := os.Stat(scanRes.Photos[1].Path); err != nil {
		t.Fatalf("original copied file disappeared: %v", err)
	}
	if _, err := os.Stat(copyRes.Added[0].Path); err != nil {
		t.Fatalf("copied file missing at %s: %v", copyRes.Added[0].Path, err)
	}

	// Cannot delete library root; deleting BestShots removes folder and both photos inside it,
	// and RestoreFolder brings them right back.
	if _, err := lib.DeleteFolder(t.Context(), root); err == nil {
		t.Fatal("DeleteFolder(root) should fail")
	}
	delFolderRes, err := lib.DeleteFolder(t.Context(), targetDir)
	if err != nil {
		t.Fatalf("DeleteFolder(BestShots): %v", err)
	}
	if len(delFolderRes.DeletedIDs) != 2 || delFolderRes.TrashedPath == "" {
		t.Fatalf("DeleteFolder result = %+v, want 2 deleted IDs and trashed path", delFolderRes)
	}
	if _, err := os.Stat(targetDir); !os.IsNotExist(err) {
		t.Fatalf("deleted folder still exists: %v", err)
	}

	restoredPhotos, err := lib.RestoreFolder(t.Context(), delFolderRes.Folder, delFolderRes.TrashedPath, delFolderRes.Photos)
	if err != nil || len(restoredPhotos) != 2 {
		t.Fatalf("RestoreFolder = %d photos, err=%v", len(restoredPhotos), err)
	}
	if st, err := os.Stat(targetDir); err != nil || !st.IsDir() {
		t.Fatalf("restored folder missing: %v", err)
	}
}

package sync

import (
	"path/filepath"
	"testing"
)

func assertStoreRow[T comparable](t *testing.T, want T, get func() (T, bool, error)) {
	t.Helper()
	got, found, err := get()
	if err != nil || !found || got != want {
		t.Fatalf("get = %+v, %t, %v; want %+v", got, found, err, want)
	}
}

func assertStoreMissing[T any](t *testing.T, get func() (T, bool, error)) {
	t.Helper()
	if got, found, err := get(); err != nil || found {
		t.Fatalf("get = %+v, %t, %v; want missing", got, found, err)
	}
}

func requireStoreOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestSyncStoreCRUDAndPairDeletion(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "data", "sync.sqlite3")
	store, err := OpenStore(dbPath)
	requireStoreOK(t, err)
	defer func() { store.Close() }()

	var vacuum, timeout int
	requireStoreOK(t, store.db.QueryRow("PRAGMA auto_vacuum").Scan(&vacuum))
	requireStoreOK(t, store.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout))
	if vacuum != 2 || timeout != 3000 || store.db.Stats().MaxOpenConnections != 1 {
		t.Fatalf("auto_vacuum=%d busy_timeout=%d stats=%+v", vacuum, timeout, store.db.Stats())
	}

	cursor := PairCursor{PairID: "pair", AccountID: "account", LocalRoot: "/photos", RemoteRootID: "remote",
		RemoteRootName: "Photos", Mode: ModeMirror, ChangeToken: "start", LastSyncAt: 7, Paused: true}
	getCursor := func() (PairCursor, bool, error) { return store.GetPairCursor(ctx, "pair") }
	assertStoreMissing(t, getCursor)
	requireStoreOK(t, store.SavePairCursor(ctx, cursor))
	cursor.ChangeToken, cursor.Paused = "next", false
	requireStoreOK(t, store.SavePairCursor(ctx, cursor))
	assertStoreRow(t, cursor, getCursor)

	entry := SyncEntry{PairID: "pair", RelPath: "album/café.jpg", DriveFileID: "file", DriveParentID: "album",
		BaseSize: 10, BaseMD5: "hash", BaseLocalMtime: 11, BaseRemoteMtime: 12, DriveRevision: "2",
		State: EntrySynced, LastError: "", UpdatedAt: 13}
	getEntry := func() (SyncEntry, bool, error) { return store.GetEntry(ctx, "pair", "album\\cafe\u0301.jpg") }
	assertStoreMissing(t, getEntry)
	requireStoreOK(t, store.UpsertEntry(ctx, entry))
	entry.DriveRevision = "3"
	requireStoreOK(t, store.UpsertEntry(ctx, entry))
	assertStoreRow(t, entry, getEntry)
	assertStoreRow(t, entry, func() (SyncEntry, bool, error) { return store.GetEntryByDriveID(ctx, "pair", "file") })
	requireStoreOK(t, store.UpdateEntryState(ctx, "pair", entry.RelPath, EntryError, "network"))
	list, err := store.ListEntries(ctx, "pair")
	requireStoreOK(t, err)
	if len(list) != 1 || list[0].State != EntryError || list[0].LastError != "network" || list[0].UpdatedAt <= 13 {
		t.Fatalf("entries = %+v", list)
	}
	requireStoreOK(t, store.DeleteEntry(ctx, "pair", entry.RelPath))
	assertStoreMissing(t, getEntry)
	requireStoreOK(t, store.UpsertEntry(ctx, entry))

	session := TransferSession{PairID: "pair", RelPath: entry.RelPath, SessionURI: "session", TempPath: ".part",
		Direction: DirectionUpload, FileSize: 10, FileMtime: 11, Offset: 1, ExpectedMD5: "hash", ExpiresAt: 20}
	getSession := func() (TransferSession, bool, error) {
		return store.GetTransferSession(ctx, "pair", entry.RelPath, DirectionUpload)
	}
	assertStoreMissing(t, getSession)
	requireStoreOK(t, store.SaveTransferSession(ctx, session))
	session.Offset = 5
	requireStoreOK(t, store.SaveTransferSession(ctx, session))
	assertStoreRow(t, session, getSession)
	download := session
	download.Direction = DirectionDownload
	requireStoreOK(t, store.SaveTransferSession(ctx, download))
	requireStoreOK(t, store.DeleteTransferSession(ctx, "pair", entry.RelPath, DirectionUpload))
	assertStoreMissing(t, getSession)
	requireStoreOK(t, store.SaveTransferSession(ctx, session))

	conflict := ConflictItem{ID: "conflict", PairID: "pair", LocalRoot: "/photos", RelPath: entry.RelPath, DriveFileID: "file",
		LocalSize: 10, LocalMtime: 11, LocalMD5: "a", RemoteSize: 12, RemoteMtime: 13, RemoteMD5: "b",
		RemoteDevice: "device", DetectedAt: 16}
	other := conflict
	other.ID, other.PairID, other.DetectedAt = "other", "other-pair", 17
	requireStoreOK(t, store.UpsertConflict(ctx, conflict))
	requireStoreOK(t, store.UpsertConflict(ctx, other))
	conflict.RemoteMD5 = "updated"
	requireStoreOK(t, store.UpsertConflict(ctx, conflict))
	conflicts, err := store.ListConflicts(ctx, "")
	requireStoreOK(t, err)
	if len(conflicts) != 2 || conflicts[0] != other || conflicts[1] != conflict {
		t.Fatalf("all conflicts = %+v", conflicts)
	}
	requireStoreOK(t, store.DeleteConflict(ctx, conflict.ID))
	requireStoreOK(t, store.UpsertConflict(ctx, conflict))
	requireStoreOK(t, store.DeleteConflictByPath(ctx, "pair", conflict.RelPath))
	conflicts, err = store.ListConflicts(ctx, "pair")
	requireStoreOK(t, err)
	if len(conflicts) != 0 {
		t.Fatalf("remaining pair conflicts = %+v", conflicts)
	}
	requireStoreOK(t, store.UpsertConflict(ctx, conflict))

	// A failed delete must roll back every prior statement in the transaction.
	requireStoreOK(t, store.exec(ctx, `CREATE TRIGGER block_pair_delete BEFORE DELETE ON sync_pairs
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`))
	if err := store.DeletePairData(ctx, "pair"); err == nil {
		t.Fatal("expected delete to fail")
	}
	assertStoreRow(t, cursor, getCursor)
	assertStoreRow(t, entry, getEntry)
	assertStoreRow(t, session, getSession)
	conflicts, err = store.ListConflicts(ctx, "pair")
	requireStoreOK(t, err)
	if len(conflicts) != 1 || conflicts[0] != conflict {
		t.Fatalf("rolled-back conflicts = %+v", conflicts)
	}
	requireStoreOK(t, store.exec(ctx, "DROP TRIGGER block_pair_delete"))
	requireStoreOK(t, store.DeletePairData(ctx, "pair"))
	assertStoreMissing(t, getCursor)
	assertStoreMissing(t, getEntry)
	assertStoreMissing(t, getSession)
	assertStoreMissing(t, func() (TransferSession, bool, error) {
		return store.GetTransferSession(ctx, "pair", entry.RelPath, DirectionDownload)
	})
	requireStoreOK(t, store.Close())
	store, err = OpenStore(dbPath)
	requireStoreOK(t, err)
	conflicts, err = store.ListConflicts(ctx, "")
	requireStoreOK(t, err)
	if len(conflicts) != 1 || conflicts[0] != other {
		t.Fatalf("persisted conflicts = %+v", conflicts)
	}
}

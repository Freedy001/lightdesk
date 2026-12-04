package sync

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const storeSchema = `
CREATE TABLE IF NOT EXISTS sync_pairs (
	pair_id TEXT NOT NULL,
	account_id TEXT NOT NULL,
	local_root TEXT NOT NULL,
	remote_root_id TEXT NOT NULL,
	remote_root_name TEXT NOT NULL,
	mode TEXT NOT NULL,
	change_token TEXT NOT NULL,
	last_sync_at INTEGER NOT NULL,
	paused INTEGER NOT NULL,
	PRIMARY KEY (pair_id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS sync_entries (
	pair_id TEXT NOT NULL,
	rel_path TEXT NOT NULL,
	is_dir INTEGER NOT NULL,
	drive_file_id TEXT NOT NULL,
	drive_parent_id TEXT NOT NULL,
	base_size INTEGER NOT NULL,
	base_md5 TEXT NOT NULL,
	base_local_mtime INTEGER NOT NULL,
	base_remote_mtime INTEGER NOT NULL,
	drive_revision TEXT NOT NULL,
	state TEXT NOT NULL,
	last_error TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (pair_id, rel_path)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS transfer_sessions (
	pair_id TEXT NOT NULL,
	rel_path TEXT NOT NULL,
	direction TEXT NOT NULL,
	session_uri TEXT NOT NULL,
	temp_path TEXT NOT NULL,
	file_size INTEGER NOT NULL,
	file_mtime INTEGER NOT NULL,
	offset INTEGER NOT NULL,
	expected_md5 TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	PRIMARY KEY (pair_id, rel_path, direction)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS sync_conflicts (
	id TEXT NOT NULL,
	pair_id TEXT NOT NULL,
	local_root TEXT NOT NULL,
	rel_path TEXT NOT NULL,
	drive_file_id TEXT NOT NULL,
	local_size INTEGER NOT NULL,
	local_mtime INTEGER NOT NULL,
	local_md5 TEXT NOT NULL,
	remote_size INTEGER NOT NULL,
	remote_mtime INTEGER NOT NULL,
	remote_md5 TEXT NOT NULL,
	remote_device TEXT NOT NULL,
	detected_at INTEGER NOT NULL,
	PRIMARY KEY (id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS sync_device_progress (
	account_id TEXT NOT NULL,
	device_id TEXT NOT NULL,
	first_sync_at INTEGER NOT NULL,
	last_changed_at INTEGER NOT NULL,
	PRIMARY KEY (account_id, device_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS sync_entries_drive ON sync_entries(pair_id, drive_file_id);
CREATE INDEX IF NOT EXISTS sync_conflicts_path ON sync_conflicts(pair_id, rel_path);
CREATE INDEX IF NOT EXISTS sync_conflicts_detected ON sync_conflicts(detected_at DESC, id);
`

type Store struct {
	db *sql.DB
}

func OpenStore(dbPath string) (*Store, error) {
	path, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	// Upload session URIs are persisted in this database.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_pragma=busy_timeout%283000%29"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA auto_vacuum=INCREMENTAL;" + storeSchema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) exec(ctx context.Context, query string, args ...any) error {
	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}

type rowScanner interface {
	Scan(...any) error
}

func findRow[T any](value T, err error) (T, bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	return value, err == nil, err
}

func listRows[T any](rows *sql.Rows, err error, scan func(rowScanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

const pairCursorColumns = `pair_id, account_id, local_root, remote_root_id, remote_root_name,
		mode, change_token, last_sync_at, paused`

func scanPairCursor(row rowScanner) (PairCursor, error) {
	var v PairCursor
	err := row.Scan(&v.PairID, &v.AccountID, &v.LocalRoot, &v.RemoteRootID, &v.RemoteRootName,
		&v.Mode, &v.ChangeToken, &v.LastSyncAt, &v.Paused)
	return v, err
}

func (s *Store) SavePairCursor(ctx context.Context, v PairCursor) error {
	return s.exec(ctx, `INSERT INTO sync_pairs (`+pairCursorColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (pair_id) DO UPDATE SET
		account_id=excluded.account_id, local_root=excluded.local_root, remote_root_id=excluded.remote_root_id,
		remote_root_name=excluded.remote_root_name, mode=excluded.mode, change_token=excluded.change_token,
		last_sync_at=excluded.last_sync_at, paused=excluded.paused`,
		v.PairID, v.AccountID, v.LocalRoot, v.RemoteRootID, v.RemoteRootName,
		v.Mode, v.ChangeToken, v.LastSyncAt, v.Paused)
}

const syncEntryColumns = `pair_id, rel_path, is_dir, drive_file_id, drive_parent_id,
		base_size, base_md5, base_local_mtime, base_remote_mtime, drive_revision,
		state, last_error, updated_at`

func scanSyncEntry(row rowScanner) (SyncEntry, error) {
	var v SyncEntry
	err := row.Scan(&v.PairID, &v.RelPath, &v.IsDir, &v.DriveFileID, &v.DriveParentID,
		&v.BaseSize, &v.BaseMD5, &v.BaseLocalMtime, &v.BaseRemoteMtime, &v.DriveRevision,
		&v.State, &v.LastError, &v.UpdatedAt)
	return v, err
}

func (s *Store) UpsertEntry(ctx context.Context, v SyncEntry) error {
	v.RelPath = NormalizeRelPath(v.RelPath)
	return s.exec(ctx, `INSERT INTO sync_entries (`+syncEntryColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (pair_id, rel_path) DO UPDATE SET
		is_dir=excluded.is_dir, drive_file_id=excluded.drive_file_id, drive_parent_id=excluded.drive_parent_id,
		base_size=excluded.base_size, base_md5=excluded.base_md5, base_local_mtime=excluded.base_local_mtime,
		base_remote_mtime=excluded.base_remote_mtime, drive_revision=excluded.drive_revision, state=excluded.state,
		last_error=excluded.last_error, updated_at=excluded.updated_at`,
		v.PairID, v.RelPath, v.IsDir, v.DriveFileID, v.DriveParentID,
		v.BaseSize, v.BaseMD5, v.BaseLocalMtime, v.BaseRemoteMtime, v.DriveRevision,
		v.State, v.LastError, v.UpdatedAt)
}

const transferSessionColumns = `pair_id, rel_path, direction, session_uri, temp_path,
		file_size, file_mtime, offset, expected_md5, expires_at`

func scanTransferSession(row rowScanner) (TransferSession, error) {
	var v TransferSession
	err := row.Scan(&v.PairID, &v.RelPath, &v.Direction, &v.SessionURI, &v.TempPath,
		&v.FileSize, &v.FileMtime, &v.Offset, &v.ExpectedMD5, &v.ExpiresAt)
	return v, err
}

func (s *Store) SaveTransferSession(ctx context.Context, v TransferSession) error {
	v.RelPath = NormalizeRelPath(v.RelPath)
	return s.exec(ctx, `INSERT INTO transfer_sessions (`+transferSessionColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (pair_id, rel_path, direction) DO UPDATE SET
		session_uri=excluded.session_uri, temp_path=excluded.temp_path, file_size=excluded.file_size,
		file_mtime=excluded.file_mtime, offset=excluded.offset, expected_md5=excluded.expected_md5,
		expires_at=excluded.expires_at`,
		v.PairID, v.RelPath, v.Direction, v.SessionURI, v.TempPath,
		v.FileSize, v.FileMtime, v.Offset, v.ExpectedMD5, v.ExpiresAt)
}

const conflictItemColumns = `id, pair_id, local_root, rel_path, drive_file_id,
		local_size, local_mtime, local_md5, remote_size, remote_mtime,
		remote_md5, remote_device, detected_at`

func scanConflictItem(row rowScanner) (ConflictItem, error) {
	var v ConflictItem
	err := row.Scan(&v.ID, &v.PairID, &v.LocalRoot, &v.RelPath, &v.DriveFileID,
		&v.LocalSize, &v.LocalMtime, &v.LocalMD5, &v.RemoteSize, &v.RemoteMtime,
		&v.RemoteMD5, &v.RemoteDevice, &v.DetectedAt)
	return v, err
}

func (s *Store) UpsertConflict(ctx context.Context, v ConflictItem) error {
	v.RelPath = NormalizeRelPath(v.RelPath)
	return s.exec(ctx, `INSERT INTO sync_conflicts (`+conflictItemColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
		pair_id=excluded.pair_id, local_root=excluded.local_root, rel_path=excluded.rel_path,
		drive_file_id=excluded.drive_file_id, local_size=excluded.local_size, local_mtime=excluded.local_mtime,
		local_md5=excluded.local_md5, remote_size=excluded.remote_size, remote_mtime=excluded.remote_mtime,
		remote_md5=excluded.remote_md5, remote_device=excluded.remote_device, detected_at=excluded.detected_at`,
		v.ID, v.PairID, v.LocalRoot, v.RelPath, v.DriveFileID,
		v.LocalSize, v.LocalMtime, v.LocalMD5, v.RemoteSize, v.RemoteMtime,
		v.RemoteMD5, v.RemoteDevice, v.DetectedAt)
}

func (s *Store) GetPairCursor(ctx context.Context, pairID string) (PairCursor, bool, error) {
	return findRow(scanPairCursor(s.db.QueryRowContext(ctx, "SELECT "+pairCursorColumns+" FROM sync_pairs WHERE pair_id=?", pairID)))
}

func (s *Store) DeletePairData(ctx context.Context, pairID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, query := range []string{
		"DELETE FROM sync_conflicts WHERE pair_id=?",
		"DELETE FROM transfer_sessions WHERE pair_id=?",
		"DELETE FROM sync_entries WHERE pair_id=?",
		"DELETE FROM sync_pairs WHERE pair_id=?",
	} {
		if _, err := tx.ExecContext(ctx, query, pairID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListEntries(ctx context.Context, pairID string) ([]SyncEntry, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+syncEntryColumns+" FROM sync_entries WHERE pair_id=? ORDER BY rel_path", pairID)
	return listRows(rows, err, scanSyncEntry)
}

func (s *Store) GetEntry(ctx context.Context, pairID, relPath string) (SyncEntry, bool, error) {
	return findRow(scanSyncEntry(s.db.QueryRowContext(ctx, "SELECT "+syncEntryColumns+
		" FROM sync_entries WHERE pair_id=? AND rel_path=?", pairID, NormalizeRelPath(relPath))))
}

func (s *Store) GetEntryByDriveID(ctx context.Context, pairID, driveFileID string) (SyncEntry, bool, error) {
	if driveFileID == "" {
		return SyncEntry{}, false, nil
	}
	return findRow(scanSyncEntry(s.db.QueryRowContext(ctx, "SELECT "+syncEntryColumns+
		" FROM sync_entries WHERE pair_id=? AND drive_file_id=? ORDER BY rel_path LIMIT 1", pairID, driveFileID)))
}

func (s *Store) UpdateEntryState(ctx context.Context, pairID, relPath string, state EntryState, lastErr string) error {
	return s.exec(ctx, "UPDATE sync_entries SET state=?, last_error=?, updated_at=? WHERE pair_id=? AND rel_path=?",
		state, lastErr, time.Now().UnixNano(), pairID, NormalizeRelPath(relPath))
}

func (s *Store) DeleteEntry(ctx context.Context, pairID, relPath string) error {
	return s.exec(ctx, "DELETE FROM sync_entries WHERE pair_id=? AND rel_path=?", pairID, NormalizeRelPath(relPath))
}

func (s *Store) GetTransferSession(ctx context.Context, pairID, relPath string, dir TransferDirection) (TransferSession, bool, error) {
	return findRow(scanTransferSession(s.db.QueryRowContext(ctx, "SELECT "+transferSessionColumns+
		" FROM transfer_sessions WHERE pair_id=? AND rel_path=? AND direction=?", pairID, NormalizeRelPath(relPath), dir)))
}

func (s *Store) DeleteTransferSession(ctx context.Context, pairID, relPath string, dir TransferDirection) error {
	return s.exec(ctx, "DELETE FROM transfer_sessions WHERE pair_id=? AND rel_path=? AND direction=?", pairID, NormalizeRelPath(relPath), dir)
}

func (s *Store) ListConflicts(ctx context.Context, pairID string) ([]ConflictItem, error) {
	query := "SELECT " + conflictItemColumns + " FROM sync_conflicts"
	var args []any
	if pairID != "" {
		query += " WHERE pair_id=?"
		args = append(args, pairID)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY detected_at DESC, id", args...)
	return listRows(rows, err, scanConflictItem)
}

func (s *Store) DeleteConflict(ctx context.Context, conflictID string) error {
	return s.exec(ctx, "DELETE FROM sync_conflicts WHERE id=?", conflictID)
}

func (s *Store) DeleteConflictByPath(ctx context.Context, pairID, relPath string) error {
	return s.exec(ctx, "DELETE FROM sync_conflicts WHERE pair_id=? AND rel_path=?", pairID, NormalizeRelPath(relPath))
}

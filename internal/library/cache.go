package library

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const CacheRetentionDays = 30

//goland:noinspection all
const cacheSchema = `
CREATE TABLE IF NOT EXISTS photo_metadata (
	source TEXT NOT NULL,
	path TEXT NOT NULL,
	size INTEGER NOT NULL,
	modified INTEGER NOT NULL,
	taken TEXT NOT NULL,
	date_source TEXT NOT NULL,
	orientation INTEGER NOT NULL,
	preview_start INTEGER NOT NULL,
	preview_length INTEGER NOT NULL,
	duration REAL NOT NULL DEFAULT 0,
	last_seen INTEGER NOT NULL,
	PRIMARY KEY (source, path)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS photo_metadata_seen ON photo_metadata(last_seen);
`

type metadataRow struct {
	Size, Modified              int64
	Taken, DateSource           string
	Orientation                 int
	PreviewStart, PreviewLength int64
	Duration                    float64
}

func (l *Library) openCache(ctx context.Context) (*sql.DB, error) {
	if err := os.MkdirAll(l.cache, 0700); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(l.cache, "index.sqlite3"))
	if err != nil {
		return nil, err
	}
	name := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_pragma=busy_timeout%282000%29"}
	db, err := sql.Open("sqlite", name.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA auto_vacuum=INCREMENTAL;"+cacheSchema); err != nil {
		db.Close()
		return nil, err
	}
	if err = ensureMetadataDuration(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func ensureMetadataDuration(ctx context.Context, db *sql.DB) error {
	hasDuration := func() bool {
		rows, err := db.QueryContext(ctx, "SELECT duration FROM photo_metadata LIMIT 0")
		if err != nil {
			return false
		}
		rows.Close()
		return true
	}
	if hasDuration() {
		return nil
	}
	_, err := db.ExecContext(ctx, "ALTER TABLE photo_metadata ADD COLUMN duration REAL NOT NULL DEFAULT 0")
	if err != nil && hasDuration() {
		return nil // Another scan or cache maintenance opened and migrated the database.
	}
	return err
}

//goland:noinspection all
func loadMetadata(ctx context.Context, db *sql.DB, scope string, cutoff time.Time) (map[string]metadataRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT path, size, modified, taken, date_source, orientation,
		preview_start, preview_length, duration FROM photo_metadata WHERE source=? AND last_seen>?`, scope, cutoff.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	info := make(map[string]metadataRow)
	for rows.Next() {
		var path string
		var r metadataRow
		if err := rows.Scan(&path, &r.Size, &r.Modified, &r.Taken, &r.DateSource,
			&r.Orientation, &r.PreviewStart, &r.PreviewLength, &r.Duration); err != nil {
			return nil, err
		}
		if _, err := time.Parse("2006-01-02 15:04:05", r.Taken); err != nil || len(r.Taken) != 19 {
			continue
		}
		info[path] = r
	}
	return info, rows.Err()
}

//goland:noinspection all
func saveMetadata(ctx context.Context, db *sql.DB, scope string, photos []Photo, valid map[string]bool, complete bool, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if complete {
		// An interrupted or incomplete directory traversal may have missed files.
		if _, err := tx.ExecContext(ctx, "DELETE FROM photo_metadata WHERE source=?", scope); err != nil {
			return err
		}
	}
	write, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO photo_metadata
		(source,path,size,modified,taken,date_source,orientation,preview_start,preview_length,duration,last_seen)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer write.Close()
	for _, p := range photos {
		if !valid[p.ID] {
			continue
		}
		if _, err := write.ExecContext(ctx, scope, p.relativePath, p.Size, p.Modified, p.Taken, p.DateSource,
			p.Orientation, p.PreviewStart, p.PreviewLength, p.Duration, now.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneCache removes expired metadata and previews from the local app cache.
func (l *Library) PruneCache(ctx context.Context, cutoff time.Time) error {
	if l.cache == "" {
		return nil
	}
	var indexErr error
	if _, err := os.Stat(filepath.Join(l.cache, "index.sqlite3")); !errors.Is(err, os.ErrNotExist) {
		db, err := l.openCache(ctx)
		if err == nil {
			var result sql.Result
			result, err = db.ExecContext(ctx, "DELETE FROM photo_metadata WHERE last_seen<=?", cutoff.Unix())
			if err == nil {
				if n, _ := result.RowsAffected(); n > 0 {
					_, err = db.ExecContext(ctx, "PRAGMA incremental_vacuum")
				}
			}
			db.Close()
		}
		indexErr = err
	}

	dir, err := os.Open(l.imageCache)
	if errors.Is(err, os.ErrNotExist) {
		return indexErr
	}
	if err != nil {
		return errors.Join(indexErr, err)
	}
	defer dir.Close()
	var fileErr error
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(256)
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !isPreviewFile(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if err == nil && !info.ModTime().After(cutoff) {
				err = os.Remove(filepath.Join(l.imageCache, entry.Name()))
			}
			if fileErr == nil && err != nil && !errors.Is(err, os.ErrNotExist) {
				fileErr = err
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				fileErr = errors.Join(fileErr, readErr)
			}
			return errors.Join(indexErr, fileErr)
		}
	}
}

func isPreviewFile(name string) bool {
	stem, ok := strings.CutSuffix(name, ".jpg")
	if !ok {
		return false
	}
	if digits, ok := strings.CutPrefix(stem, "preview-"); ok {
		return digits != "" && strings.Trim(digits, "0123456789") == ""
	}
	if len(stem) != 64 {
		return false
	}
	_, err := hex.DecodeString(stem)
	return err == nil
}

package search

import (
	"cmp"
	"container/heap"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lightdesk/internal/library"

	_ "modernc.org/sqlite"
)

const (
	Dimensions          = 2048
	indexBatch          = 8
	topK                = 20
	maxRetainedVersions = 2
)

var ErrIndexRequired = errors.New("需要建立照片索引")

const schema = `
CREATE TABLE IF NOT EXISTS search_sources (
	source TEXT PRIMARY KEY
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS index_versions (
	source TEXT NOT NULL,
	version TEXT NOT NULL,
	updated INTEGER NOT NULL,
	PRIMARY KEY (source, version)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS photo_vectors (
	source TEXT NOT NULL,
	version TEXT NOT NULL,
	path TEXT NOT NULL,
	size INTEGER NOT NULL,
	modified INTEGER NOT NULL,
	vector BLOB,
	failure TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source, version, path),
	CHECK ((vector IS NOT NULL AND length(vector) > 0 AND length(vector) % 4 = 0 AND failure = '') OR
	       (vector IS NULL AND failure <> ''))
) WITHOUT ROWID;
`

type IndexStatus struct {
	Enabled              bool
	Ready, Failed, Total int
}

type IndexOptions struct {
	Enable, Retry, Inspect bool
	Manual                 bool
}

// VersionCacheStats summarizes retained historical vector caches for inactive model versions.
type VersionCacheStats struct {
	Versions int
	Rows     int
	Bytes    int64
}

type storedPhoto struct {
	photo   library.Photo
	vector  []byte
	failure string
}

func (s *Service) openIndex(ctx context.Context) (*sql.DB, error) {
	if err := take(ctx, s.indexOpenLane); err != nil {
		return nil, err
	}
	defer give(s.indexOpenLane)
	cache := s.lib.CacheDir()
	if cache == "" {
		return nil, errors.New("无法访问照片缓存目录")
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(cache, "vectors.sqlite3"))
	if err != nil {
		return nil, err
	}
	name := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_pragma=busy_timeout%282000%29"}
	db, err := sql.Open("sqlite", name.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL;"); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateVectorTable(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrateVectorTable upgrades legacy fixed-8192-byte vector tables so multiple model dimensions coexist.
func migrateVectorTable(ctx context.Context, db *sql.DB) error {
	var ddl string
	err := db.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='photo_vectors'").Scan(&ddl)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.Contains(ddl, "length(vector) = 8192") {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const migrateSQL = `
CREATE TABLE photo_vectors_v2 (
	source TEXT NOT NULL,
	version TEXT NOT NULL,
	path TEXT NOT NULL,
	size INTEGER NOT NULL,
	modified INTEGER NOT NULL,
	vector BLOB,
	failure TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source, version, path),
	CHECK ((vector IS NOT NULL AND length(vector) > 0 AND length(vector) % 4 = 0 AND failure = '') OR
	       (vector IS NULL AND failure <> ''))
) WITHOUT ROWID;
INSERT INTO photo_vectors_v2 (source, version, path, size, modified, vector, failure)
	SELECT source, version, path, size, modified, vector, failure FROM photo_vectors;
DROP TABLE photo_vectors;
ALTER TABLE photo_vectors_v2 RENAME TO photo_vectors;
`
	if _, err := tx.ExecContext(ctx, migrateSQL); err != nil {
		return err
	}
	return tx.Commit()
}

// SyncIndex reconciles the current source and commits completed photos in batches.
func (s *Service) SyncIndex(ctx context.Context, model Backend, options IndexOptions, report func(IndexStatus)) error {
	scope, photos := s.lib.SearchSnapshot()
	return s.SyncIndexSnapshot(ctx, model, scope, photos, options, report)
}

// SyncIndexSnapshot indexes the captured source even when the browser opens another one.
func (s *Service) SyncIndexSnapshot(ctx context.Context, model Backend, scope library.PhotoSource, photos []library.Photo, options IndexOptions, report func(IndexStatus)) error {
	if !scope.Available() {
		return library.ErrPhotoSourceUnavailable
	}
	db, err := s.openIndex(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	version := model.IndexVersion()
	select {
	case s.indexLane <- struct{}{}:
	default:
		// Reading another directory's progress need not wait for the active build.
		if !options.Enable {
			status, _, _, err := readIndexState(ctx, db, scope, photos, version)
			if err != nil {
				return err
			}
			report(status)
			if options.Inspect || !status.Enabled {
				return nil
			}
		}
		if err := take(ctx, s.indexLane); err != nil {
			return err
		}
	}
	defer give(s.indexLane)
	if err := ctx.Err(); err != nil {
		return err
	}
	if !scope.Available() {
		return library.ErrPhotoSourceUnavailable
	}
	if options.Enable {
		if _, err := db.ExecContext(ctx, "INSERT OR IGNORE INTO search_sources VALUES (?)", scope.ID); err != nil {
			return err
		}
	}
	if options.Retry {
		if _, err := db.ExecContext(ctx, "DELETE FROM photo_vectors WHERE source=? AND version=? AND failure<>''", scope.ID, version); err != nil {
			return err
		}
	}
	status, pending, missing, err := readIndexState(ctx, db, scope, photos, version)
	if err != nil {
		return err
	}
	report(status)
	if options.Inspect || !status.Enabled {
		return nil
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO index_versions (source, version, updated) VALUES (?, ?, ?)
		ON CONFLICT(source, version) DO UPDATE SET updated=excluded.updated`,
		scope.ID, version, time.Now().Unix()); err != nil {
		return err
	}
	if scope.Complete && len(missing) > 0 {
		if !scope.Available() {
			return library.ErrPhotoSourceUnavailable
		}
		if err := deleteMissing(ctx, db, scope.ID, missing); err != nil {
			return err
		}
	}

	if runtime, ok := model.(manualIndexBackend); ok && options.Manual && len(pending) > 0 {
		finish := runtime.beginManualIndex(ctx)
		defer finish()
	}
	batch := make([]storedPhoto, 0, indexBatch)
	for _, photo := range pending {
		if err := s.waitForSearch(ctx); err != nil {
			return err
		}
		row, err := s.encodePhoto(ctx, scope, photo, model, options.Manual)
		if err != nil {
			return err
		}
		if row.photo.ID == "" {
			continue
		}
		batch = append(batch, row)
		if len(batch) == indexBatch || status.Ready == 0 {
			if err := s.commitPhotos(ctx, db, scope, version, batch, &status); err != nil {
				return err
			}
			batch = batch[:0]
			report(status)
		}
	}
	if err := s.commitPhotos(ctx, db, scope, version, batch, &status); err != nil {
		return err
	}
	report(status)
	if status.Ready+status.Failed < status.Total {
		return errors.New("部分照片已变化，请重新扫描来源")
	}
	if scope.Complete {
		return trimExcessVersions(ctx, db, scope.ID, version)
	}
	return nil
}

// trimExcessVersions keeps the active version plus at most (maxRetainedVersions-1) most recent historical versions
// so users can switch back quickly without recomputing vectors.
func trimExcessVersions(ctx context.Context, db *sql.DB, sourceID, activeVersion string) error {
	now := time.Now().Unix()
	if _, err := db.ExecContext(ctx, `INSERT INTO index_versions (source, version, updated) VALUES (?, ?, ?)
		ON CONFLICT(source, version) DO UPDATE SET updated=excluded.updated`,
		sourceID, activeVersion, now); err != nil {
		return err
	}
	// Backfill any versions in photo_vectors missing from index_versions.
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO index_versions (source, version, updated)
		SELECT DISTINCT source, version, 0 FROM photo_vectors WHERE source=?`, sourceID); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT version FROM index_versions
		WHERE source=? AND version<>? ORDER BY updated DESC, version ASC`, sourceID, activeVersion)
	if err != nil {
		return err
	}
	var others []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		others = append(others, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	keepOthers := max(0, maxRetainedVersions-1)
	if len(others) <= keepOthers {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, old := range others[keepOthers:] {
		if _, err := tx.ExecContext(ctx, "DELETE FROM photo_vectors WHERE source=? AND version=?", sourceID, old); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM index_versions WHERE source=? AND version=?", sourceID, old); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// OldCacheStats reports retained vector caches belonging to non-active model versions.
func (s *Service) OldCacheStats(ctx context.Context, sourceID, activeVersion string) (VersionCacheStats, error) {
	if s.lib == nil || s.lib.CacheDir() == "" {
		return VersionCacheStats{}, nil
	}
	path := filepath.Join(s.lib.CacheDir(), "vectors.sqlite3")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return VersionCacheStats{}, nil
	}
	db, err := s.openIndex(ctx)
	if err != nil {
		return VersionCacheStats{}, err
	}
	defer db.Close()

	var stats VersionCacheStats
	var query string
	var args []any
	if sourceID != "" {
		query = `SELECT COUNT(DISTINCT version), COUNT(*), COALESCE(SUM(length(vector)), 0)
			FROM photo_vectors WHERE source=? AND version<>? AND vector IS NOT NULL`
		args = []any{sourceID, activeVersion}
	} else {
		query = `SELECT COUNT(DISTINCT version), COUNT(*), COALESCE(SUM(length(vector)), 0)
			FROM photo_vectors WHERE version<>? AND vector IS NOT NULL`
		args = []any{activeVersion}
	}
	err = db.QueryRowContext(ctx, query, args...).Scan(&stats.Versions, &stats.Rows, &stats.Bytes)
	return stats, err
}

// PruneOldVersions deletes all retained vector rows belonging to versions other than activeVersion.
func (s *Service) PruneOldVersions(ctx context.Context, sourceID, activeVersion string) error {
	if err := take(ctx, s.indexLane); err != nil {
		return err
	}
	defer give(s.indexLane)
	if s.lib == nil || s.lib.CacheDir() == "" {
		return nil
	}
	path := filepath.Join(s.lib.CacheDir(), "vectors.sqlite3")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	db, err := s.openIndex(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if sourceID != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM photo_vectors WHERE source=? AND version<>?", sourceID, activeVersion); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM index_versions WHERE source=? AND version<>?", sourceID, activeVersion); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, "DELETE FROM photo_vectors WHERE version<>?", activeVersion); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM index_versions WHERE version<>?", activeVersion); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, _ = db.ExecContext(ctx, "VACUUM")
	return nil
}

func isIndexedSource(ctx context.Context, db *sql.DB, scopeID string) (bool, error) {
	var enabled bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM search_sources WHERE source=?)", scopeID).Scan(&enabled)
	return enabled, err
}

func readIndexState(ctx context.Context, db *sql.DB, scope library.PhotoSource, photos []library.Photo, version string) (IndexStatus, []library.Photo, []string, error) {
	enabled, err := isIndexedSource(ctx, db, scope.ID)
	status := IndexStatus{Enabled: enabled, Total: len(photos)}
	if err != nil || !enabled {
		return status, nil, nil, err
	}
	byPath := make(map[string]library.Photo, len(photos))
	for _, photo := range photos {
		byPath[photo.SearchKey()] = photo
	}
	valid := make(map[string]bool, len(photos))
	missing := make(map[string]bool)
	rows, err := db.QueryContext(ctx, "SELECT version, path, size, modified, failure FROM photo_vectors WHERE source=?", scope.ID)
	if err != nil {
		return status, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var storedVersion, path, failure string
		var size, modified int64
		if err := rows.Scan(&storedVersion, &path, &size, &modified, &failure); err != nil {
			return status, nil, nil, err
		}
		photo, ok := byPath[path]
		if !ok {
			missing[path] = true
			continue
		}
		if storedVersion != version || size != photo.Size || modified != photo.Modified {
			continue
		}
		valid[path] = true
		if failure == "" {
			status.Ready++
		} else {
			status.Failed++
		}
	}
	var pending []library.Photo
	for _, photo := range photos {
		if !valid[photo.SearchKey()] {
			pending = append(pending, photo)
		}
	}
	var removed []string
	for path := range missing {
		removed = append(removed, path)
	}
	return status, pending, removed, rows.Err()
}

func deleteMissing(ctx context.Context, db *sql.DB, source string, paths []string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, path := range paths {
		if _, err := tx.ExecContext(ctx, "DELETE FROM photo_vectors WHERE source=? AND path=?", source, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type manualIndexBackend interface {
	beginManualIndex(context.Context) func()
	embedding(ctx context.Context, text string, jpeg []byte, manualIndex bool) ([]float32, error)
}

func (s *Service) encodePhoto(ctx context.Context, scope library.PhotoSource, photo library.Photo, model Backend, manual bool) (storedPhoto, error) {
	input, err := s.lib.IndexJPEG(ctx, scope, photo, backendEmbedSide(model))
	if ctx.Err() != nil {
		return storedPhoto{}, ctx.Err()
	}
	if err != nil {
		if !scope.Available() {
			return storedPhoto{}, library.ErrPhotoSourceUnavailable
		}
		if scope.ValidateIndexPhoto(photo) != nil {
			return storedPhoto{}, nil
		}
		return storedPhoto{photo: photo, failure: err.Error()}, nil
	}
	if err := s.waitForSearch(ctx); err != nil {
		return storedPhoto{}, err
	}
	var values []float32
	if runtime, ok := model.(manualIndexBackend); ok && manual {
		values, err = runtime.embedding(ctx, "", input, true)
	} else {
		values, err = model.Embed(ctx, "", input)
	}
	if err != nil {
		return storedPhoto{}, err
	}
	dims := backendDims(model)
	vector, err := unitVector(values, dims)
	if err != nil {
		return storedPhoto{}, err
	}
	blob := make([]byte, dims*4)
	for i, value := range vector {
		binary.LittleEndian.PutUint32(blob[4*i:], math.Float32bits(value))
	}
	return storedPhoto{photo: photo, vector: blob}, nil
}

func (s *Service) commitPhotos(ctx context.Context, db *sql.DB, scope library.PhotoSource, version string, batch []storedPhoto, status *IndexStatus) error {
	if len(batch) == 0 {
		return ctx.Err()
	}
	if !scope.Available() {
		return library.ErrPhotoSourceUnavailable
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, row := range batch {
		photo := row.photo
		if scope.ValidateIndexPhoto(photo) != nil {
			continue
		}
		var vector any
		if row.vector != nil {
			vector = row.vector
		}
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO photo_vectors
			(source,version,path,size,modified,vector,failure) VALUES (?,?,?,?,?,?,?)`,
			scope.ID, version, photo.SearchKey(), photo.Size, photo.Modified, vector, row.failure)
		if err != nil {
			return err
		}
		if row.failure == "" {
			status.Ready++
		} else {
			status.Failed++
		}
	}
	return tx.Commit()
}

func unitVector(values []float32, dims int) ([]float32, error) {
	if dims <= 0 {
		return nil, errors.New("向量维度配置无效")
	}
	if len(values) != dims {
		return nil, fmt.Errorf("模型返回 %d 维向量，需要 %d 维", len(values), dims)
	}
	var norm float64
	for _, value := range values {
		norm += float64(value) * float64(value)
	}
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return nil, errors.New("模型返回无效向量")
	}
	unit := make([]float32, dims)
	norm = math.Sqrt(norm)
	for i, value := range values {
		unit[i] = float32(float64(value) / norm)
	}
	return unit, nil
}

type candidate struct {
	photo library.Photo
	score float64
}

func compareCandidates(a, b candidate) int {
	if order := cmp.Compare(b.score, a.score); order != 0 {
		return order
	}
	return cmp.Compare(a.photo.SearchKey(), b.photo.SearchKey())
}

type candidateHeap []candidate

func (h candidateHeap) Len() int           { return len(h) }
func (h candidateHeap) Less(i, j int) bool { return compareCandidates(h[i], h[j]) > 0 }
func (h candidateHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *candidateHeap) Push(value any)    { *h = append(*h, value.(candidate)) }
func (h *candidateHeap) Pop() any {
	last := len(*h) - 1
	value := (*h)[last]
	*h = (*h)[:last]
	return value
}

func (s *Service) recall(ctx context.Context, scope library.PhotoSource, version string, dims int, photos []library.Photo, query []float32) ([]library.Photo, error) {
	db, err := s.openIndex(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	enabled, err := isIndexedSource(ctx, db, scope.ID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrIndexRequired
	}
	byPath := make(map[string]library.Photo, len(photos))
	paths := make([]string, 0, len(photos))
	for _, photo := range photos {
		path := photo.SearchKey()
		if _, exists := byPath[path]; !exists {
			paths = append(paths, path)
		}
		byPath[path] = photo
	}
	slices.Sort(paths)
	var best candidateHeap
	expectedBytes := dims * 4
	for chunk := range slices.Chunk(paths, 256) {
		args := make([]any, 0, len(chunk)+2)
		args = append(args, scope.ID, version)
		for _, path := range chunk {
			args = append(args, path)
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		rows, err := db.QueryContext(ctx, `SELECT path,size,modified,vector FROM photo_vectors
			WHERE source=? AND version=? AND vector IS NOT NULL AND path IN (`+placeholders+")", args...)
		if err != nil {
			return nil, err
		}
		err = scoreRows(rows, byPath, query, expectedBytes, &best)
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(best, compareCandidates)
	out := make([]library.Photo, 0, len(best))
	for _, hit := range best {
		if s.lib.ValidateSearchPhoto(scope, hit.photo) == nil {
			out = append(out, hit.photo)
		}
	}
	if !s.lib.SearchSourceAvailable(scope) {
		return nil, library.ErrPhotoSourceUnavailable
	}
	return out, ctx.Err()
}

func scoreRows(rows *sql.Rows, photos map[string]library.Photo, query []float32, expectedBytes int, best *candidateHeap) error {
	for rows.Next() {
		var path string
		var size, modified int64
		var vector sql.RawBytes
		if err := rows.Scan(&path, &size, &modified, &vector); err != nil {
			return err
		}
		photo := photos[path]
		if len(vector) != expectedBytes || size != photo.Size || modified != photo.Modified {
			continue
		}
		var score float64
		for i, value := range query {
			score += float64(value) * float64(math.Float32frombits(binary.LittleEndian.Uint32(vector[i*4:])))
		}
		if math.IsNaN(score) || math.IsInf(score, 0) {
			continue
		}
		hit := candidate{photo: photo, score: score}
		if len(*best) < topK {
			heap.Push(best, hit)
		} else if compareCandidates(hit, (*best)[0]) < 0 {
			(*best)[0] = hit
			heap.Fix(best, 0)
		}
	}
	return rows.Err()
}

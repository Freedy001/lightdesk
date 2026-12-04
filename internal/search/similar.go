package search

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"lightdesk/internal/cull"
	"lightdesk/internal/library"
)

type SimilarRequest struct {
	Source   library.PhotoSource
	Target   library.Photo
	Eligible []library.Photo
	Limit    int // Defaults to 24 when nonpositive.
}

func (s *Service) SearchSimilar(ctx context.Context, model Backend, req SimilarRequest) ([]library.Photo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil || s.lib == nil || req.Target.IsVideo() {
		return nil, nil
	}
	if req.Limit <= 0 {
		req.Limit = 24
	}
	photos := similarCandidates(req)
	if len(photos) == 0 {
		return nil, nil
	}
	if !req.Source.Available() || s.lib.PhotoSource() != req.Source {
		return nil, library.ErrPhotoSourceUnavailable
	}
	if err := s.lib.ValidateSearchPhoto(req.Source, req.Target); err != nil {
		return nil, err
	}

	s.startSearch()
	defer s.finishSearch()
	var out []library.Photo
	if model != nil {
		// The local path also covers stale indices and unavailable model runtimes.
		if ranked, err := s.rankSimilarVectors(ctx, model, req, photos); err == nil {
			out = s.similarResults(ctx, req, ranked)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		ranked, err := s.rankSimilarThumbnails(ctx, req, photos)
		if err != nil {
			return nil, err
		}
		out = s.similarResults(ctx, req, ranked)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !req.Source.Available() || s.lib.PhotoSource() != req.Source {
		return nil, library.ErrPhotoSourceUnavailable
	}
	return out, nil
}

func (s *Service) similarResults(ctx context.Context, req SimilarRequest, ranked []candidate) []library.Photo {
	slices.SortStableFunc(ranked, compareCandidates)
	out := make([]library.Photo, 0, min(req.Limit, len(ranked)))
	for _, hit := range ranked {
		if ctx.Err() != nil {
			break
		}
		if s.lib.ValidateSearchPhoto(req.Source, hit.photo) == nil {
			out = append(out, hit.photo)
			if len(out) == req.Limit {
				break
			}
		}
	}
	return out
}

func similarCandidates(req SimilarRequest) []library.Photo {
	seenIDs := map[string]bool{req.Target.ID: true}
	seenPaths := map[string]bool{req.Target.RelativePath(): true}
	photos := make([]library.Photo, 0, len(req.Eligible))
	for _, photo := range req.Eligible {
		path := photo.RelativePath()
		if photo.IsVideo() || (photo.ID != "" && seenIDs[photo.ID]) || (path != "" && seenPaths[path]) {
			continue
		}
		photos = append(photos, photo)
		seenIDs[photo.ID], seenPaths[path] = true, true
	}
	return photos
}

func (s *Service) rankSimilarVectors(ctx context.Context, model Backend, req SimilarRequest, photos []library.Photo) ([]candidate, error) {
	cache := s.lib.CacheDir()
	if cache == "" {
		return nil, ErrIndexRequired
	}
	path, err := filepath.Abs(filepath.Join(cache, "vectors.sqlite3"))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrIndexRequired
		}
		return nil, err
	}
	name := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&_pragma=busy_timeout%282000%29"}
	db, err := sql.Open("sqlite", name.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	enabled, err := isIndexedSource(ctx, db, req.Source.ID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrIndexRequired
	}

	version, dims := model.IndexVersion(), backendDims(model)
	byPath := make(map[string]library.Photo, len(photos))
	paths := make([]string, 0, len(photos))
	for _, photo := range photos {
		relative := photo.RelativePath()
		byPath[relative] = photo
		paths = append(paths, relative)
	}
	var query []float32
	var ranked []candidate
	for batch := range slices.Chunk(paths, 256) {
		args := make([]any, 0, len(batch)+2)
		args = append(args, req.Source.ID, version)
		for _, relative := range batch {
			args = append(args, relative)
		}
		params := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		rows, err := db.QueryContext(ctx, `SELECT path,size,modified,vector FROM photo_vectors
			WHERE source=? AND version=? AND vector IS NOT NULL AND path IN (`+params+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var relative string
			var size, modified int64
			var blob sql.RawBytes
			if err := rows.Scan(&relative, &size, &modified, &blob); err != nil {
				rows.Close()
				return nil, err
			}
			photo := byPath[relative]
			if len(blob) != dims*4 || size != photo.Size || modified != photo.Modified {
				continue
			}
			// Resolve the target only when there is an indexed candidate to compare.
			if query == nil {
				query, err = s.similarQueryVector(ctx, db, model, req, version, dims)
				if err != nil {
					rows.Close()
					return nil, err
				}
			}
			if similarity := similarCosine(query, blob); similarity >= 0.55 {
				ranked = append(ranked, candidate{photo: photo, score: similarity})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return ranked, nil
}

func (s *Service) similarQueryVector(ctx context.Context, db *sql.DB, model Backend, req SimilarRequest, version string, dims int) ([]float32, error) {
	target := req.Target
	var blob []byte
	err := db.QueryRowContext(ctx, `SELECT vector FROM photo_vectors
		WHERE source=? AND version=? AND path=? AND size=? AND modified=? AND vector IS NOT NULL`,
		req.Source.ID, version, target.RelativePath(), target.Size, target.Modified).Scan(&blob)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if len(blob) == dims*4 {
		vector := make([]float32, dims)
		for i := range vector {
			vector[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))
		}
		if unit, err := unitVector(vector, dims); err == nil {
			return unit, nil
		}
	}
	pixels, err := s.lib.SearchJPEG(ctx, req.Source, target, backendEmbedSide(model))
	if err != nil {
		return nil, err
	}
	values, err := model.Embed(ctx, "", pixels)
	if err != nil {
		return nil, err
	}
	return unitVector(values, dims)
}

func similarCosine(query []float32, blob []byte) float64 {
	var dot, norm float64
	for i, value := range query {
		indexed := float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:])))
		dot += float64(value) * indexed
		norm += indexed * indexed
	}
	// The query is unit length. Degenerate vectors yield NaN and fail the cutoff.
	return dot / math.Sqrt(norm)
}

type similarThumbnail struct {
	hash   uint64
	colors [4 * 4 * 3]float64
}

func (s *Service) readSimilarThumbnail(ctx context.Context, scope library.PhotoSource, photo library.Photo) (similarThumbnail, error) {
	pixels, err := s.lib.SearchJPEG(ctx, scope, photo, 128)
	if err != nil {
		return similarThumbnail{}, err
	}
	img, err := jpeg.Decode(bytes.NewReader(pixels))
	if err != nil {
		return similarThumbnail{}, err
	}
	return thumbnailFeatures(img), nil
}

func thumbnailFeatures(img image.Image) similarThumbnail {
	feature := similarThumbnail{hash: cull.ComputeDHash(img)}
	bounds := img.Bounds()
	for gy := range 4 {
		y0 := bounds.Min.Y + gy*bounds.Dy()/4
		y1 := max(y0+1, bounds.Min.Y+(gy+1)*bounds.Dy()/4)
		for gx := range 4 {
			x0 := bounds.Min.X + gx*bounds.Dx()/4
			x1 := max(x0+1, bounds.Min.X+(gx+1)*bounds.Dx()/4)
			var red, green, blue uint64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					r, g, b, _ := img.At(x, y).RGBA()
					red, green, blue = red+uint64(r), green+uint64(g), blue+uint64(b)
				}
			}
			scale := 65535 * float64((x1-x0)*(y1-y0))
			offset := (gy*4 + gx) * 3
			feature.colors[offset] = float64(red) / scale
			feature.colors[offset+1] = float64(green) / scale
			feature.colors[offset+2] = float64(blue) / scale
		}
	}
	return feature
}

func compareThumbnails(a, b similarThumbnail) float64 {
	// Unrelated hashes typically differ in half their bits.
	shape := max(0, 1-float64(cull.HammingDistance(a.hash, b.hash))/32)
	var diff float64
	for i, color := range a.colors {
		diff += math.Abs(color - b.colors[i])
	}
	color := max(0, 1-1.5*diff/float64(len(a.colors)))
	return 0.55*shape + 0.45*color
}

func (s *Service) rankSimilarThumbnails(ctx context.Context, req SimilarRequest, photos []library.Photo) ([]candidate, error) {
	target, err := s.readSimilarThumbnail(ctx, req.Source, req.Target)
	if err != nil {
		return nil, err
	}
	scores := make([]float64, len(photos))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(4, len(photos)) {
		workers.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				feature, err := s.readSimilarThumbnail(ctx, req.Source, photos[i])
				if err == nil {
					scores[i] = compareThumbnails(target, feature)
				}
			}
		})
	}
dispatch:
	for i := range photos {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var ranked []candidate
	for i, score := range scores {
		if score >= 0.62 {
			ranked = append(ranked, candidate{photo: photos[i], score: score})
		}
	}
	return ranked, nil
}

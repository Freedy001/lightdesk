package search

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"lightdesk/internal/platform"
	"lightdesk/internal/library"
)

const (
	embeddingSide = 512
	rerankingSide = 1024
	rerankBatch   = 4
	rerankLimit   = 30 * time.Second
)

// Backend abstracts local model runtimes and external embedding/rerank services.
type Backend interface {
	IndexVersion() string
	Dimensions() int
	SupportsRerank() bool
	EmbedSide() int
	RerankSide() int
	Embed(ctx context.Context, text string, jpeg []byte) ([]float32, error)
	Rerank(ctx context.Context, query string, images [][]byte) ([]float64, error)
}

// RerankReconfigurable changes the reranker without reloading the embedding model.
type RerankReconfigurable interface {
	ReconfigureRerank(ctx context.Context, runtimeRoot, modelsDir string, enabled bool, spec LocalModelSpec) error
}

// MemoryPressureAware applies a pressure level and returns deferred memory cleanup.
type MemoryPressureAware interface {
	SetPressure(platform.MemoryPressure) func(context.Context)
}

// RerankTimeoutPolicy overrides the default timeout for the entire reranking pass.
// A zero timeout leaves the pass bounded by the caller's context and the backend's own limits.
type RerankTimeoutPolicy interface {
	RerankTimeout() time.Duration
}

func backendDims(model Backend) int {
	if d := model.Dimensions(); d > 0 {
		return d
	}
	return Dimensions
}

func backendEmbedSide(model Backend) int {
	if side := model.EmbedSide(); side > 0 {
		return side
	}
	return embeddingSide
}

func backendRerankSide(model Backend) int {
	if side := model.RerankSide(); side > 0 {
		return side
	}
	return rerankingSide
}

type Service struct {
	lib           *library.Library
	indexLane     chan struct{}
	indexOpenLane chan struct{}
	mu            sync.Mutex
	searches      int
	idle          chan struct{}
}

func New(lib *library.Library) *Service {
	return &Service{
		lib:           lib,
		indexLane:     make(chan struct{}, 1),
		indexOpenLane: make(chan struct{}, 1),
	}
}

type Request struct {
	Source     library.PhotoSource
	Query      string
	Eligible   []library.Photo
	Candidates []library.Photo // Set for a retry of the same query and candidate list.
}

type Stage int

const (
	Recalled Stage = iota
	Scoring
	Ranked
)

type Update struct {
	Stage       Stage
	Photos      []library.Photo
	Done, Total int
}

func ValidateQuery(query string) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", errors.New("请输入照片描述")
	}
	if utf8.RuneCountInString(query) > 512 {
		return "", errors.New("照片描述最多 512 个字符")
	}
	return query, nil
}

// Search emits recall results first, then optionally runs reranking before emitting final order.
func (s *Service) Search(ctx context.Context, model Backend, req Request, emit func(Update)) error {
	query, err := ValidateQuery(req.Query)
	if err != nil {
		return err
	}
	if !s.lib.SearchSourceAvailable(req.Source) {
		return library.ErrPhotoSourceUnavailable
	}
	s.startSearch()
	defer s.finishSearch()
	dims := backendDims(model)
	candidates := req.Candidates
	if candidates == nil && len(req.Eligible) > 0 {
		values, err := model.Embed(ctx, query, nil)
		if err != nil {
			return err
		}
		vector, err := unitVector(values, dims)
		if err != nil {
			return err
		}
		candidates, err = s.recall(ctx, req.Source, model.IndexVersion(), dims, req.Eligible, vector)
		if err != nil {
			return err
		}
	}
	emit(Update{Stage: Recalled, Photos: candidates, Total: len(candidates)})
	if len(candidates) == 0 {
		return nil
	}
	if !model.SupportsRerank() {
		emit(Update{Stage: Ranked, Photos: candidates, Done: len(candidates), Total: len(candidates)})
		return nil
	}
	timeout := rerankLimit
	if policy, ok := model.(RerankTimeoutPolicy); ok {
		timeout = policy.RerankTimeout()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	ranked, err := s.rerank(ctx, model, req.Source, query, candidates, emit)
	if err != nil {
		return err
	}
	emit(Update{Stage: Ranked, Photos: ranked, Done: len(ranked), Total: len(candidates)})
	return nil
}

func (s *Service) rerank(ctx context.Context, model Backend, scope library.PhotoSource, query string, candidates []library.Photo, emit func(Update)) ([]library.Photo, error) {
	side := backendRerankSide(model)
	scored := make([]candidate, 0, len(candidates))
	for batch := range slices.Chunk(candidates, rerankBatch) {
		var images [][]byte
		for _, photo := range batch {
			pixels, err := s.lib.SearchJPEG(ctx, scope, photo, side)
			if err != nil {
				if !s.lib.SearchSourceAvailable(scope) {
					return nil, library.ErrPhotoSourceUnavailable
				}
				return nil, err
			}
			images = append(images, pixels)
		}
		scores, err := model.Rerank(ctx, query, images)
		if err != nil {
			return nil, err
		}
		if len(scores) != len(images) {
			return nil, errors.New("精排分数数量与候选照片数量不一致")
		}
		for i, score := range scores {
			if math.IsNaN(score) || score < 0 || score > 1 {
				return nil, fmt.Errorf("第 %d 张候选照片的精排分数无效", len(scored)+1)
			}
			scored = append(scored, candidate{photo: batch[i], score: score})
		}
		emit(Update{Stage: Scoring, Done: len(scored), Total: len(candidates)})
	}
	if !s.lib.SearchSourceAvailable(scope) {
		return nil, library.ErrPhotoSourceUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(scored, func(a, b candidate) int {
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		return 0
	})
	out := make([]library.Photo, 0, len(scored))
	for _, hit := range scored {
		if s.lib.ValidateSearchPhoto(scope, hit.photo) == nil {
			out = append(out, hit.photo)
		}
	}
	return out, nil
}

func (s *Service) startSearch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.searches == 0 {
		s.idle = make(chan struct{})
	}
	s.searches++
}

func (s *Service) finishSearch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.searches--
	if s.searches == 0 {
		close(s.idle)
	}
}

func (s *Service) waitForSearch(ctx context.Context) error {
	for {
		s.mu.Lock()
		idle, waiting := s.idle, s.searches > 0
		s.mu.Unlock()
		if !waiting {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-idle:
		}
	}
}

func take(ctx context.Context, lane chan struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case lane <- struct{}{}:
		if err := ctx.Err(); err != nil {
			give(lane)
			return err
		}
		return nil
	}
}

func give(lane chan struct{}) { <-lane }

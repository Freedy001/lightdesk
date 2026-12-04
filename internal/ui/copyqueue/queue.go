package copyqueue

import (
	"context"
	"fmt"
	"math"
	"time"

	"lightdesk/internal/server"
	"lightdesk/internal/ui/format"
)

const speedWindow = 2 * time.Second

type key struct {
	id     string
	byDate bool
}

// Batch is a group of deduplicated photos sharing the same byDate setting.
type Batch struct {
	Photos []server.Photo
	Bytes  int64
	ByDate bool
}

type speedSample struct {
	at          time.Time
	transferred int64
}

// Queue manages sequential copy batches, progress, speed sampling, and ETA.
type Queue struct {
	Ctx         context.Context
	Destination string
	Started     time.Time
	Clipboard   bool

	seen    map[key]bool
	pending []Batch

	Total, Settled           int
	TotalBytes, SettledBytes int64
	Progress                 server.Progress
	Result                   server.CopyResult
	speedSamples             []speedSample
}

// New creates a new Queue targeting destination.
func New(ctx context.Context, destination string, started time.Time) *Queue {
	q := &Queue{
		Ctx:         ctx,
		Destination: destination,
		Started:     started,
		seen:        make(map[key]bool),
	}
	q.RecordSpeedSample(started, 0)
	return q
}

// Enqueue appends any unseen items as a new batch and reports whether the queue
// transitioned from empty to non-empty (i.e. the caller should start processing).
func (q *Queue) Enqueue(photos []server.Photo, byDate bool) (shouldStart bool) {
	if q.seen == nil {
		q.seen = make(map[key]bool)
	}
	batch := Batch{ByDate: byDate}
	for _, photo := range photos {
		id := photo.ID
		if photo.AssetID != "" {
			id = photo.AssetID
		}
		k := key{id: id, byDate: byDate}
		if q.seen[k] {
			continue
		}
		q.seen[k] = true
		batch.Photos = append(batch.Photos, photo)
		batch.Bytes += photo.Size
	}
	if len(batch.Photos) == 0 {
		return false
	}
	start := q.Total == 0
	q.Total += len(batch.Photos)
	q.TotalBytes += batch.Bytes
	q.pending = append(q.pending, batch)
	return start
}

// NextBatch pops the next pending batch and resets in-flight progress.
func (q *Queue) NextBatch() (Batch, bool) {
	if len(q.pending) == 0 {
		return Batch{}, false
	}
	batch := q.pending[0]
	q.pending[0] = Batch{}
	q.pending = q.pending[1:]
	q.Progress = server.Progress{}
	return batch, true
}

// HasPending reports whether more batches are waiting to run.
func (q *Queue) HasPending() bool {
	return len(q.pending) > 0
}

// SettleBatch folds a finished batch result into the cumulative totals.
func (q *Queue) SettleBatch(batch Batch, result server.CopyResult, finished time.Time) {
	q.Result.Copied += result.Copied
	q.Result.Skipped += result.Skipped
	q.Result.Transferred += result.Transferred
	q.RecordSpeedSample(finished, q.Result.Transferred)
	q.Result.Errors = append(q.Result.Errors, result.Errors...)
	q.Settled += len(batch.Photos)
	q.SettledBytes += batch.Bytes
	if result.Cancelled || (q.Ctx != nil && q.Ctx.Err() != nil) {
		q.Result.Cancelled = true
	}
}

// Status describes the outcome of the completed queue.
func (q *Queue) Status(err error) string {
	result := q.Result
	switch {
	case result.Cancelled && q.Clipboard:
		return "已取消复制到剪贴板"
	case result.Cancelled:
		return "复制已取消，已完成的文件保留"
	case err != nil:
		return "复制失败 · " + format.Error(err)
	case result.Copied == 0 && len(result.Errors) > 0:
		return "复制失败 · " + result.Errors[0]
	case q.Clipboard:
		return fmt.Sprintf("已复制 %d 张照片到剪贴板", result.Copied)
	default:
		return fmt.Sprintf("已复制 %d 张照片", result.Copied)
	}
}

// RecordSpeedSample appends a transferred-byte sample and prunes old ones outside the window.
func (q *Queue) RecordSpeedSample(at time.Time, transferred int64) {
	// Keep one sample at or before the window boundary as a baseline.
	cutoff := at.Add(-speedWindow)
	first := 0
	for first+1 < len(q.speedSamples) && !q.speedSamples[first+1].at.After(cutoff) {
		first++
	}
	if first > 0 {
		q.speedSamples = append(q.speedSamples[:0], q.speedSamples[first:]...)
	}
	q.speedSamples = append(q.speedSamples, speedSample{at, transferred})
}

// TransferSpeed computes the recent sliding-window throughput string.
func (q *Queue) TransferSpeed(now time.Time) string {
	if len(q.speedSamples) == 0 {
		return "— MB/s"
	}
	latest := q.speedSamples[len(q.speedSamples)-1]
	if now.Before(latest.at) {
		now = latest.at
	}
	if now.Sub(latest.at) >= speedWindow {
		return "0 KB/s"
	}
	cutoff := now.Add(-speedWindow)
	base := q.speedSamples[0]
	for _, sample := range q.speedSamples[1:] {
		if sample.at.After(cutoff) {
			break
		}
		base = sample
	}
	elapsed := min(now.Sub(base.at), speedWindow)
	if elapsed < 400*time.Millisecond || len(q.speedSamples) < 2 {
		return "— MB/s"
	}
	rate := float64(latest.transferred-base.transferred) / elapsed.Seconds()
	switch {
	case rate >= 1<<30:
		return fmt.Sprintf("%.1f GB/s", rate/(1<<30))
	case rate >= 1<<20:
		return fmt.Sprintf("%.1f MB/s", rate/(1<<20))
	default:
		return fmt.Sprintf("%.0f KB/s", rate/(1<<10))
	}
}

// RemainingTime estimates remaining transfer duration.
func (q *Queue) RemainingTime(now time.Time) string {
	remaining := q.TotalBytes - q.SettledBytes - q.Progress.BytesDone
	elapsed := now.Sub(q.Started)
	transferred := q.Result.Transferred + q.Progress.Transferred
	switch {
	case remaining <= 0:
		return "即将完成"
	case elapsed < 800*time.Millisecond || transferred <= 0:
		return "正在估算剩余时间…"
	}
	seconds := math.Ceil(float64(remaining) * elapsed.Seconds() / float64(transferred))
	switch {
	case seconds >= 3600:
		return fmt.Sprintf("剩余约 %.0f 小时 %02.0f 分", math.Floor(seconds/3600), math.Floor(math.Mod(seconds, 3600)/60))
	case seconds >= 60:
		return fmt.Sprintf("剩余约 %.0f 分 %02.0f 秒", math.Floor(seconds/60), math.Mod(seconds, 60))
	default:
		return fmt.Sprintf("剩余约 %.0f 秒", seconds)
	}
}

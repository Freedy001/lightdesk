package copyqueue

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"lightdesk/internal/server"
	"lightdesk/internal/ui/format"
)

const speedWindow = 2 * time.Second

// Item is a single photo queued for copying.
type Item struct {
	ID   string
	Size int64
}

type key struct {
	id     string
	byDate bool
}

// Batch is a group of deduplicated photo IDs sharing the same byDate setting.
type Batch struct {
	IDs    []string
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
func (q *Queue) Enqueue(items []Item, byDate bool) (shouldStart bool) {
	if q.seen == nil {
		q.seen = make(map[key]bool)
	}
	batch := Batch{ByDate: byDate}
	for _, item := range items {
		k := key{id: item.ID, byDate: byDate}
		if q.seen[k] {
			continue
		}
		q.seen[k] = true
		batch.IDs = append(batch.IDs, item.ID)
		batch.Bytes += item.Size
	}
	if len(batch.IDs) == 0 {
		return false
	}
	start := q.Total == 0
	q.Total += len(batch.IDs)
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
	q.Result.Bytes += result.Bytes
	q.Result.Transferred += result.Transferred
	q.RecordSpeedSample(finished, q.Result.Transferred)
	q.Result.Errors = append(q.Result.Errors, result.Errors...)
	q.Settled += len(batch.IDs)
	q.SettledBytes += batch.Bytes
	if result.Cancelled || (q.Ctx != nil && q.Ctx.Err() != nil) {
		q.Result.Cancelled = true
	}
}

// Summary formats the final status line and detailed result modal text.
func (q *Queue) Summary(err error) (status, detail string) {
	result := q.Result
	status = fmt.Sprintf("已复制 %d 张照片", result.Copied)
	heading := status
	switch {
	case result.Cancelled:
		status = "复制已取消，已完成的文件保留"
		heading = fmt.Sprintf("复制已取消 · 已复制 %d 张", result.Copied)
	case err != nil:
		status = "复制失败 · " + format.Error(err)
		heading = fmt.Sprintf("%s · 已复制 %d 张", status, result.Copied)
	}
	detail = fmt.Sprintf("%s · %s\n跳过同名文件 %d 张 · 失败 %d 张",
		heading, format.Bytes(result.Bytes), result.Skipped, len(result.Errors))
	if len(result.Errors) > 0 {
		detail += "\n\n" + strings.Join(result.Errors, "\n")
	}
	return status, detail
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

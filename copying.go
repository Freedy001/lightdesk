package main

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"a7c-browser/internal/library"
)

type copyItem struct {
	id   string
	size int64
}

type copyKey struct {
	id     string
	byDate bool
}

type copyBatch struct {
	ids    []string
	bytes  int64
	byDate bool
}

const copySpeedWindow = 2 * time.Second

type copySpeedSample struct {
	at          time.Time
	transferred int64
}

type copyQueue struct {
	ctx         context.Context
	destination string
	started     time.Time
	seen        map[copyKey]bool
	pending     []copyBatch

	total, settled           int
	totalBytes, settledBytes int64
	progress                 library.Progress
	result                   library.CopyResult
	speedSamples             []copySpeedSample
}

func (a *browser) canQueueCopy() bool {
	return !a.picking && !a.stopping && (a.task == "" || a.copyQueue != nil)
}

func (a *browser) copySelected() {
	if !a.canQueueCopy() || len(a.selected) == 0 {
		return
	}
	chosen := make([]int, 0, len(a.selected))
	for i := range a.selected {
		chosen = append(chosen, i)
	}
	sort.Slice(chosen, func(i, j int) bool { return a.selected[chosen[i]] < a.selected[chosen[j]] })
	items := make([]copyItem, 0, len(chosen))
	for _, i := range chosen {
		p := a.photos[i]
		items = append(items, copyItem{p.ID, p.Size})
	}
	a.queueCopy(items, a.byDate)
}

func (a *browser) exportDates(dates map[string]bool) {
	if !a.canQueueCopy() {
		return
	}
	var items []copyItem
	for _, p := range a.photos {
		if dates[p.Date] {
			items = append(items, copyItem{p.ID, p.Size})
		}
	}
	a.queueCopy(items, true)
}

func (a *browser) queueCopy(items []copyItem, byDate bool) {
	if !a.canQueueCopy() || len(items) == 0 {
		return
	}
	if a.destination == "" {
		a.pickFolder(false, func() { a.queueCopy(items, byDate) })
		return
	}
	q := a.copyQueue
	if q == nil {
		ctx, cancel := context.WithCancel(a.ctx)
		q = &copyQueue{
			ctx: ctx, destination: a.destination, started: time.Now(), seen: make(map[copyKey]bool),
		}
		q.recordSpeedSample(q.started, 0)
		a.task, a.cancel, a.stopping = copyTask, cancel, false
		a.copyQueue, a.copyResult, a.status = q, "", ""
	}
	batch := copyBatch{byDate: byDate}
	for _, item := range items {
		key := copyKey{id: item.id, byDate: byDate}
		if q.seen[key] {
			continue
		}
		q.seen[key] = true
		batch.ids = append(batch.ids, item.id)
		batch.bytes += item.size
	}
	if len(batch.ids) == 0 {
		return
	}
	start := q.total == 0
	q.total += len(batch.ids)
	q.totalBytes += batch.bytes
	q.pending = append(q.pending, batch)
	if start {
		a.startCopyBatch(q)
	}
}

func (a *browser) startCopyBatch(q *copyQueue) {
	batch := q.pending[0]
	q.pending[0] = copyBatch{}
	q.pending = q.pending[1:]
	q.progress = library.Progress{}
	a.jobs.Go(func() {
		var last time.Time
		result, err := a.lib.Copy(q.ctx, batch.ids, q.destination, batch.byDate, func(p library.Progress) {
			if now := time.Now(); now.Sub(last) >= 120*time.Millisecond {
				last = now
				a.update(func() {
					q.progress = p
					q.recordSpeedSample(now, q.result.Transferred+p.Transferred)
				})
			}
		})
		finished := time.Now()
		a.update(func() {
			q.result.Copied += result.Copied
			q.result.Skipped += result.Skipped
			q.result.Bytes += result.Bytes
			q.result.Transferred += result.Transferred
			q.recordSpeedSample(finished, q.result.Transferred)
			q.result.Errors = append(q.result.Errors, result.Errors...)
			q.settled += len(batch.ids)
			q.settledBytes += batch.bytes
			switch {
			case result.Cancelled || q.ctx.Err() != nil:
				q.result.Cancelled = true
			case err == nil && len(q.pending) > 0:
				a.startCopyBatch(q)
				return
			}
			a.finishCopy(q, err)
		})
	})
}

func (a *browser) finishCopy(q *copyQueue, err error) {
	a.cancel()
	a.task, a.cancel, a.stopping, a.copyQueue = "", nil, false, nil
	result := q.result
	a.status = fmt.Sprintf("已复制 %d 张照片", result.Copied)
	heading := a.status
	switch {
	case result.Cancelled:
		a.status = "复制已取消，已完成的文件保留"
		heading = fmt.Sprintf("复制已取消 · 已复制 %d 张", result.Copied)
	case err != nil:
		a.status = "复制失败 · " + errorText(err)
		heading = fmt.Sprintf("%s · 已复制 %d 张", a.status, result.Copied)
	}
	a.copyResult = fmt.Sprintf("%s · %s\n跳过同名文件 %d 张 · 失败 %d 张",
		heading, formatBytes(result.Bytes), result.Skipped, len(result.Errors))
	if len(result.Errors) > 0 {
		a.copyResult += "\n\n" + strings.Join(result.Errors, "\n")
	}
}

func (q *copyQueue) recordSpeedSample(at time.Time, transferred int64) {
	// Keep one sample at or before the window boundary as a baseline.
	cutoff := at.Add(-copySpeedWindow)
	first := 0
	for first+1 < len(q.speedSamples) && !q.speedSamples[first+1].at.After(cutoff) {
		first++
	}
	if first > 0 {
		q.speedSamples = append(q.speedSamples[:0], q.speedSamples[first:]...)
	}
	q.speedSamples = append(q.speedSamples, copySpeedSample{at, transferred})
}

func (q *copyQueue) transferSpeed(now time.Time) string {
	if len(q.speedSamples) == 0 {
		return "— MB/s"
	}
	latest := q.speedSamples[len(q.speedSamples)-1]
	if now.Before(latest.at) {
		now = latest.at
	}
	if now.Sub(latest.at) >= copySpeedWindow {
		return "0 KB/s"
	}
	cutoff := now.Add(-copySpeedWindow)
	base := q.speedSamples[0]
	for _, sample := range q.speedSamples[1:] {
		if sample.at.After(cutoff) {
			break
		}
		base = sample
	}
	elapsed := min(now.Sub(base.at), copySpeedWindow)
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

func (q *copyQueue) remainingTime(now time.Time) string {
	remaining := q.totalBytes - q.settledBytes - q.progress.BytesDone
	elapsed := now.Sub(q.started)
	transferred := q.result.Transferred + q.progress.Transferred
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

package main

import (
	"testing"
	"time"

	"a7c-browser/internal/library"
)

func TestCopyRemainingTimeIncludesAppendedBytes(t *testing.T) {
	q := copyQueue{started: time.Now(), totalBytes: 1200, settledBytes: 100,
		result:   library.CopyResult{Transferred: 100},
		progress: library.Progress{BytesDone: 200, Transferred: 200}}
	now := q.started.Add(3 * time.Second)
	if got := q.remainingTime(now); got != "剩余约 9 秒" {
		t.Fatalf("initial estimate: %q", got)
	}
	q.totalBytes += 600
	if got := q.remainingTime(now); got != "剩余约 15 秒" {
		t.Fatalf("appended work was not reflected: %q", got)
	}
}

func TestCopySpeedUsesRecentTransferAndDropsWhileIdle(t *testing.T) {
	var q copyQueue
	start := time.Unix(0, 0)
	q.recordSpeedSample(start, 0)
	if got := q.transferSpeed(start); got != "— MB/s" {
		t.Fatalf("speed before sampling: %q", got)
	}
	for i, mib := range []int64{4, 8, 24, 40} {
		q.recordSpeedSample(start.Add(time.Duration(i+1)*time.Second), mib<<20)
	}
	if got := q.transferSpeed(start.Add(4 * time.Second)); got != "16.0 MB/s" {
		t.Fatalf("recent speed: %q", got)
	}
	if got := q.transferSpeed(start.Add(6 * time.Second)); got != "0 KB/s" {
		t.Fatalf("speed after stalled transfer: %q", got)
	}
}

package copyqueue

import (
	"testing"
	"time"

	"lightdesk/internal/library"
)

func TestCopyRemainingTimeIncludesAppendedBytes(t *testing.T) {
	q := Queue{
		Started:      time.Now(),
		TotalBytes:   1200,
		SettledBytes: 100,
		Result:       library.CopyResult{Transferred: 100},
		Progress:     library.Progress{BytesDone: 200, Transferred: 200},
	}
	now := q.Started.Add(3 * time.Second)
	if got := q.RemainingTime(now); got != "剩余约 9 秒" {
		t.Fatalf("initial estimate: %q", got)
	}
	q.TotalBytes += 600
	if got := q.RemainingTime(now); got != "剩余约 15 秒" {
		t.Fatalf("appended work was not reflected: %q", got)
	}
}

func TestCopySpeedUsesRecentTransferAndDropsWhileIdle(t *testing.T) {
	var q Queue
	start := time.Unix(0, 0)
	q.RecordSpeedSample(start, 0)
	if got := q.TransferSpeed(start); got != "— MB/s" {
		t.Fatalf("speed before sampling: %q", got)
	}
	for i, mib := range []int64{4, 8, 24, 40} {
		q.RecordSpeedSample(start.Add(time.Duration(i+1)*time.Second), mib<<20)
	}
	if got := q.TransferSpeed(start.Add(4 * time.Second)); got != "16.0 MB/s" {
		t.Fatalf("recent speed: %q", got)
	}
	if got := q.TransferSpeed(start.Add(6 * time.Second)); got != "0 KB/s" {
		t.Fatalf("speed after stalled transfer: %q", got)
	}
}

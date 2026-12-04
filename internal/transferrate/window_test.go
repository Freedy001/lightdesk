package transferrate

import (
	"testing"
	"time"
)

func TestTotalRateKeepsBaselineAndReturnsZeroWhenIdle(t *testing.T) {
	start := time.Unix(100, 0)
	span, minimum := 2*time.Second, 400*time.Millisecond
	var w Window[struct{}]
	if _, ok := w.TotalRate(start, span, minimum); ok {
		t.Fatal("rate available before first sample")
	}
	w.RecordTotal(start, 0, span)
	w.RecordTotal(start.Add(399*time.Millisecond), 399, span)
	if _, ok := w.TotalRate(start.Add(399*time.Millisecond), span, minimum); ok {
		t.Fatal("rate available before minimum duration")
	}
	if got, ok := w.TotalRate(start.Add(400*time.Millisecond), span, minimum); got != 997.5 || !ok {
		t.Fatalf("rate at threshold = %v, %v", got, ok)
	}
	w.RecordTotal(start.Add(time.Second), 1024, span)
	w.RecordTotal(start.Add(3*time.Second), 3072, span)
	if got, ok := w.TotalRate(start.Add(2*time.Second), span, minimum); got != 1024 || !ok {
		t.Fatalf("rate before latest timestamp = %v, %v", got, ok)
	}
	if got, ok := w.TotalRate(start.Add(5*time.Second), span, minimum); got != 0 || !ok {
		t.Fatalf("rate after idle window = %v, %v", got, ok)
	}
}

func TestDeltaRateClipsIntervalsAndFiltersKinds(t *testing.T) {
	start := time.Unix(100, 0)
	end := start.Add(8 * time.Second)
	const span = 4 * time.Second
	var w Window[string]
	w.RecordDelta(end.Add(-span), 4096, 0, "download", span)
	w.RecordDelta(end, 8192, 8*time.Second, "upload", span)
	w.RecordDelta(end, 2048, 0, "download", span)
	uploads := func(kind string) bool { return kind == "upload" }
	all := func(string) bool { return true }
	if got := w.DeltaRate(end, start, span, time.Second, all); got != 1536 {
		t.Fatalf("combined rate = %v, want 1536", got)
	}
	if got := w.DeltaRate(end.Add(2*time.Second), start, span, time.Second, uploads); got != 512 {
		t.Fatalf("partly expired upload rate = %v, want 512", got)
	}
	if got := w.DeltaRate(end.Add(span), start, span, time.Second, all); got != 0 {
		t.Fatalf("expired rate = %v, want 0", got)
	}
	w.Reset()
	if got := w.DeltaRate(end, start, span, time.Second, all); got != 0 {
		t.Fatalf("rate after reset = %v, want 0", got)
	}
}

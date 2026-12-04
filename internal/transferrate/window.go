// Package transferrate computes sliding-window byte rates for transfer progress.
package transferrate

import "time"

type sample[K any] struct {
	at      time.Time
	bytes   int64
	elapsed time.Duration
	kind    K
}

// Window holds samples in time order. The zero value is ready to use.
// Use cumulative totals or byte deltas within a single window.
type Window[K any] struct {
	samples []sample[K]
}

// Reset discards all recorded samples.
func (w *Window[K]) Reset() { w.samples = nil }

// RecordTotal records a cumulative byte count, keeping one pre-window sample as a baseline.
func (w *Window[K]) RecordTotal(at time.Time, bytes int64, span time.Duration) {
	w.record(sample[K]{at: at, bytes: bytes}, span, 1)
}

// RecordDelta records newly transferred bytes. Elapsed is the time those bytes took to transfer.
func (w *Window[K]) RecordDelta(at time.Time, bytes int64, elapsed time.Duration, kind K, span time.Duration) {
	w.record(sample[K]{at: at, bytes: bytes, elapsed: elapsed, kind: kind}, span, 0)
}

func (w *Window[K]) record(next sample[K], span time.Duration, keep int) {
	cutoff := next.at.Add(-span)
	first := 0
	for first+keep < len(w.samples) && !w.samples[first+keep].at.After(cutoff) {
		first++
	}
	if first > 0 && keep > 0 {
		// Reuse storage for cumulative samples, which may retain most of the window.
		w.samples = w.samples[:copy(w.samples, w.samples[first:])]
	} else {
		w.samples = w.samples[first:]
	}
	w.samples = append(w.samples, next)
}

// TotalRate calculates the rate from cumulative samples. The second result reports
// whether a rate is available, including a zero rate after a full window of inactivity.
func (w *Window[K]) TotalRate(now time.Time, span, minimum time.Duration) (float64, bool) {
	if len(w.samples) == 0 {
		return 0, false
	}
	latest := w.samples[len(w.samples)-1]
	if now.Before(latest.at) {
		now = latest.at
	}
	if now.Sub(latest.at) >= span {
		return 0, true
	}
	cutoff := now.Add(-span)
	base := w.samples[0]
	for _, s := range w.samples[1:] {
		if s.at.After(cutoff) {
			break
		}
		base = s
	}
	elapsed := min(now.Sub(base.at), span)
	if elapsed < minimum || len(w.samples) < 2 {
		return 0, false
	}
	return float64(latest.bytes-base.bytes) / elapsed.Seconds(), true
}

// DeltaRate calculates the rate from byte deltas of included kinds. A completed
// transfer interval contributes the fraction of its bytes that overlaps the window.
func (w *Window[K]) DeltaRate(now, started time.Time, span, minimum time.Duration, include func(K) bool) float64 {
	window := min(span, now.Sub(started))
	if started.IsZero() || window < minimum {
		return 0
	}
	cutoff := now.Add(-window)
	var bytes float64
	for _, s := range w.samples {
		if !s.at.After(cutoff) || !include(s.kind) {
			continue
		}
		if overlap := s.at.Sub(cutoff); s.elapsed > overlap {
			bytes += float64(s.bytes) * float64(overlap) / float64(s.elapsed)
		} else {
			bytes += float64(s.bytes)
		}
	}
	return bytes / window.Seconds()
}

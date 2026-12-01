package format

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// Error returns a user-facing error message, translating context cancellation.
func Error(err error) string {
	if errors.Is(err, context.Canceled) {
		return "操作已取消"
	}
	return err.Error()
}

// Bytes formats a byte count as KB, MB, or GB.
func Bytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
}

// Duration formats a clip length in minutes and seconds, or hours for long clips.
func Duration(seconds float64) string {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return "–:–"
	}
	total := max(1, int64(math.Round(seconds)))
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, total/60%60, total%60)
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

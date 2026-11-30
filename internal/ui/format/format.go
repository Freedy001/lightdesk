package format

import (
	"context"
	"errors"
	"fmt"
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

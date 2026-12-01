//go:build !darwin && !linux && !windows

package platform

import "context"

func WatchMemoryPressure(_ context.Context, _ func(MemoryPressure)) {}

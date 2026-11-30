//go:build !darwin

package platform

import "context"

func WatchMemoryPressure(_ context.Context, _ func(MemoryPressure)) {}

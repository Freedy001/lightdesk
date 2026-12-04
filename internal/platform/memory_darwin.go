package platform

import (
	"context"

	"github.com/ebitengine/purego"
)

// WatchMemoryPressure reports macOS system pressure changes until ctx is canceled.
func WatchMemoryPressure(ctx context.Context, report func(MemoryPressure)) {
	const normalMask, warnMask, criticalMask = 1, 2, 4
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return
	}
	defer purego.Dlclose(lib)
	sourceType, err := purego.Dlsym(lib, "_dispatch_source_type_memorypressure")
	if err != nil {
		return
	}
	var (
		getQueue   func(int, uintptr) uintptr
		create     func(uintptr, uintptr, uintptr, uintptr) uintptr
		setHandler func(uintptr, uintptr)
		getData    func(uintptr) uintptr
		resume     func(uintptr)
		cancel     func(uintptr)
		release    func(uintptr)
	)
	for _, symbol := range []struct {
		name   string
		target any
	}{
		{"dispatch_get_global_queue", &getQueue},
		{"dispatch_source_create", &create},
		{"dispatch_source_set_event_handler_f", &setHandler},
		{"dispatch_source_get_data", &getData},
		{"dispatch_resume", &resume},
		{"dispatch_source_cancel", &cancel},
		{"dispatch_release", &release},
	} {
		address, err := purego.Dlsym(lib, symbol.name)
		if err != nil {
			return
		}
		purego.RegisterFunc(symbol.target, address)
	}
	source := create(sourceType, 0, normalMask|warnMask|criticalMask, getQueue(0, 0))
	if source == 0 {
		return
	}
	updates := make(chan MemoryPressure, 1)
	setHandler(source, purego.NewCallback(func(_ uintptr) {
		mask := getData(source)
		level := MemoryNormal
		switch {
		case mask&criticalMask != 0:
			level = MemoryCritical
		case mask&warnMask != 0:
			level = MemoryWarning
		}
		select {
		case <-updates:
		default:
		}
		updates <- level
	}))
	resume(source)
	defer func() {
		cancel(source)
		release(source)
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case level := <-updates:
			report(level)
		}
	}
}

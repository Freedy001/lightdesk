//go:build windows

package platform

import (
	"context"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var (
	modKernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatus = modKernel32.NewProc("GlobalMemoryStatusEx")
)

func windowsMemoryStatus() (memoryStatusEx, bool) {
	var status memoryStatusEx
	status.Length = uint32(unsafe.Sizeof(status))
	r1, _, _ := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&status)))
	return status, r1 != 0
}

// WatchMemoryPressure polls Windows GlobalMemoryStatusEx for memory load pressure.
func WatchMemoryPressure(ctx context.Context, report func(MemoryPressure)) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	last := MemoryNormal
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			status, ok := windowsMemoryStatus()
			if !ok {
				continue
			}
			level := MemoryNormal
			switch {
			case status.MemoryLoad >= 92:
				level = MemoryCritical
			case status.MemoryLoad >= 84:
				level = MemoryWarning
			}
			if level != last {
				last = level
				report(level)
			}
		}
	}
}

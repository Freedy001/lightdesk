//go:build linux

package platform

import (
	"bufio"
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

// WatchMemoryPressure polls Linux /proc/meminfo to report low-memory transitions.
func WatchMemoryPressure(ctx context.Context, report func(MemoryPressure)) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	last := MemoryNormal
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			total, avail := linuxMemInfo()
			if total == 0 {
				continue
			}
			freeRatio := float64(avail) / float64(total)
			level := MemoryNormal
			switch {
			case freeRatio < 0.08:
				level = MemoryCritical
			case freeRatio < 0.16:
				level = MemoryWarning
			}
			if level != last {
				last = level
				report(level)
			}
		}
	}
}

func linuxMemInfo() (totalBytes, availBytes uint64) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			totalBytes = parseProcKB(line)
		case strings.HasPrefix(line, "MemAvailable:"):
			availBytes = parseProcKB(line)
		}
		if totalBytes > 0 && availBytes > 0 {
			break
		}
	}
	return totalBytes, availBytes
}

func parseProcKB(line string) uint64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	kb, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return kb * 1024
}

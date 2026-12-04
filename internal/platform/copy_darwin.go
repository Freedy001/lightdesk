package platform

import (
	"bytes"

	"golang.org/x/sys/unix"
)

func CopyPasses(path string) int64 {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) == nil {
		switch string(bytes.TrimRight(fs.Fstypename[:], "\x00")) {
		case "exfat", "msdos":
			// These filesystems use the exclusive-create fallback after staging.
			return 2
		}
	}
	return 1
}

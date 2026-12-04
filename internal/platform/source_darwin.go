package platform

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

type volumeAttributes struct {
	bitmapCount, reserved           uint16
	common, volume, dir, file, fork uint32
}

type volumeUUID struct {
	length uint32
	uuid   [16]byte
}

var getVolumeAttrs = sync.OnceValue(func() func(string, *volumeAttributes, *volumeUUID, uintptr, uint32) int32 {
	handle, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	symbol, err := purego.Dlsym(handle, "getattrlist")
	if err != nil {
		_ = purego.Dlclose(handle)
		return nil
	}
	var getAttrs func(string, *volumeAttributes, *volumeUUID, uintptr, uint32) int32
	purego.RegisterFunc(&getAttrs, symbol)
	return getAttrs
})

func SourceIdentity(root string, info fs.FileInfo) string {
	// getattrlist expects the mounted volume's root for ATTR_VOL_UUID.
	var stat unix.Statfs_t
	if getAttrs := getVolumeAttrs(); getAttrs != nil && unix.Statfs(root, &stat) == nil {
		mount := string(bytes.TrimRight(stat.Mntonname[:], "\x00"))
		rel, err := filepath.Rel(mount, root)
		if err == nil && filepath.IsLocal(rel) {
			attrs := volumeAttributes{bitmapCount: 5, volume: unix.ATTR_VOL_INFO | unix.ATTR_VOL_UUID}
			var id volumeUUID
			if getAttrs(mount, &attrs, &id, 20, 0) == 0 && id.length >= 20 && id.uuid != [16]byte{} {
				return "volume:" + hex.EncodeToString(id.uuid[:]) + ":" + rel
			}
		}
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("path:%s:%d:%d:%d:%d", root, st.Dev, st.Ino, st.Birthtimespec.Sec, st.Birthtimespec.Nsec)
	}
	return "path:" + root
}

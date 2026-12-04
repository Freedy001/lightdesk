package platform

import (
	"errors"
	"os"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type macTrash struct {
	clsPool        objc.Class
	clsString      objc.Class
	clsURL         objc.Class
	clsFileManager objc.Class

	selAlloc       objc.SEL
	selInit        objc.SEL
	selDrain       objc.SEL
	selStrWithUTF8 objc.SEL
	selFileURL     objc.SEL
	selPath        objc.SEL
	selDefaultMgr  objc.SEL
	selTrashItem   objc.SEL
	selCode        objc.SEL
	selLocalized   objc.SEL
	selUTF8String  objc.SEL
}

var loadMacTrash = sync.OnceValue(func() *macTrash {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_LOCAL); err != nil {
		return nil
	}
	t := &macTrash{
		clsPool:        objc.GetClass("NSAutoreleasePool"),
		clsString:      objc.GetClass("NSString"),
		clsURL:         objc.GetClass("NSURL"),
		clsFileManager: objc.GetClass("NSFileManager"),
		selAlloc:       objc.RegisterName("alloc"),
		selInit:        objc.RegisterName("init"),
		selDrain:       objc.RegisterName("drain"),
		selStrWithUTF8: objc.RegisterName("stringWithUTF8String:"),
		selFileURL:     objc.RegisterName("fileURLWithPath:"),
		selPath:        objc.RegisterName("path"),
		selDefaultMgr:  objc.RegisterName("defaultManager"),
		selTrashItem:   objc.RegisterName("trashItemAtURL:resultingItemURL:error:"),
		selCode:        objc.RegisterName("code"),
		selLocalized:   objc.RegisterName("localizedDescription"),
		selUTF8String:  objc.RegisterName("UTF8String"),
	}
	if t.clsPool == 0 || t.clsString == 0 || t.clsURL == 0 || t.clsFileManager == 0 {
		return nil
	}
	return t
})

// TrashFile moves path (file or directory) to the macOS Trash and returns the
// resulting path inside Trash so the caller can restore it on Undo (Cmd+Z).
// If the volume does not support Trash, it falls back to os.RemoveAll and
// returns an empty trashedPath.
func TrashFile(path string) (string, error) {
	t := loadMacTrash()
	if t == nil {
		return "", os.RemoveAll(path)
	}
	pool := objc.ID(t.clsPool).Send(t.selAlloc).Send(t.selInit)
	defer pool.Send(t.selDrain)

	nsPath := objc.ID(t.clsString).Send(t.selStrWithUTF8, path)
	if nsPath == 0 {
		return "", errors.New("无法编码文件路径")
	}
	url := objc.ID(t.clsURL).Send(t.selFileURL, nsPath)
	if url == 0 {
		return "", errors.New("无法创建文件 URL")
	}
	fm := objc.ID(t.clsFileManager).Send(t.selDefaultMgr)
	var resultingURL objc.ID
	var nsErr objc.ID
	res := fm.Send(t.selTrashItem, url, uintptr(unsafe.Pointer(&resultingURL)), uintptr(unsafe.Pointer(&nsErr)))
	if byte(res) != 0 {
		if resultingURL != 0 {
			if pStr := resultingURL.Send(t.selPath); pStr != 0 {
				if ptr := pStr.Send(t.selUTF8String); ptr != 0 {
					return cString(uintptr(ptr)), nil
				}
			}
		}
		return "", nil
	}
	if nsErr != 0 {
		const nsFeatureUnsupportedError = 3328
		if int(nsErr.Send(t.selCode)) == nsFeatureUnsupportedError {
			return "", os.RemoveAll(path)
		}
		if desc := nsErr.Send(t.selLocalized); desc != 0 {
			if ptr := desc.Send(t.selUTF8String); ptr != 0 {
				return "", errors.New(cString(uintptr(ptr)))
			}
		}
	}
	return "", errors.New("无法将文件移到废纸篓")
}

func cString(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	p := (*byte)(unsafe.Pointer(ptr))
	var n int
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

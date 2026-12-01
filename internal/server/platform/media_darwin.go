package platform

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const SupportsNativeMedia = true

type mediaSize struct{ W, H float64 }

var mediaSelectors sync.Map

func mediaSEL(name string) objc.SEL {
	if sel, ok := mediaSelectors.Load(name); ok {
		return sel.(objc.SEL)
	}
	sel := objc.RegisterName(name)
	mediaSelectors.Store(name, sel)
	return sel
}

func mediaSend(id objc.ID, name string, args ...any) objc.ID {
	return id.Send(mediaSEL(name), args...)
}

func mediaClass(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func mediaString(s string) objc.ID {
	return mediaSend(mediaClass("NSString"), "stringWithUTF8String:", s)
}

func mediaText(id objc.ID) string {
	return objc.Send[string](id, mediaSEL("UTF8String"))
}

func mediaError(err objc.ID, fallback string) error {
	if reason := mediaText(mediaSend(err, "localizedDescription")); reason != "" {
		if detail := mediaText(mediaSend(err, "localizedFailureReason")); detail != "" && detail != reason {
			reason += " · " + detail
		}
		return errors.New(reason)
	}
	return errors.New(fallback)
}

// Cocoa's autorelease pools belong to OS threads. Every call group runs on one
// thread and returns owned objects or Go values before draining its pool.
func withMediaPool() func() {
	runtime.LockOSThread()
	pool := mediaSend(mediaClass("NSAutoreleasePool"), "new")
	return func() {
		mediaSend(pool, "drain")
		runtime.UnlockOSThread()
	}
}

func mediaFramework(name string) uintptr {
	handle, _ := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_LAZY|purego.RTLD_LOCAL)
	return handle
}

func mediaObjectSymbol(handle uintptr, name string) objc.ID {
	addr, err := purego.Dlsym(handle, name)
	if err != nil {
		return 0
	}
	return **(**objc.ID)(unsafe.Pointer(&addr))
}

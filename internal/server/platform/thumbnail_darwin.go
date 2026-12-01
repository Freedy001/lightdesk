package platform

import (
	"bytes"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type jpegImageIO struct {
	release           func(object uintptr)
	createData        func(allocator uintptr, data []byte, count int) uintptr
	createDataNoCopy  func(allocator uintptr, bytes *byte, count int, bytesDeallocator uintptr) uintptr
	createMutableData func(allocator uintptr, capacity int) uintptr
	dataBytes         func(data uintptr) *byte
	dataLength        func(data uintptr) int
	createNumber      func(allocator uintptr, numberType int, value *int32) uintptr
	createString      func(allocator uintptr, value string, encoding uint32) uintptr
	createDictionary  func(allocator uintptr, keys, values []uintptr, count int, keyCallbacks, valueCallbacks uintptr) uintptr
	createSource      func(data, options uintptr) uintptr
	createThumbnail   func(source uintptr, index uint, options uintptr) uintptr
	imageWidth        func(image uintptr) uint
	imageHeight       func(image uintptr) uint
	createDestination func(data, format uintptr, count uint, options uintptr) uintptr
	addImage          func(destination, image, options uintptr)
	finalize          func(destination uintptr) bool

	allocatorNull                uintptr
	maxPixelSize, alwaysGenerate uintptr
	withTransform, shouldCache   uintptr
	keyCallbacks, valueCallbacks uintptr
	trueValue, falseValue        uintptr
	jpegType                     uintptr
}

var loadJPEGImageIO = sync.OnceValue(func() *jpegImageIO {
	var handles []uintptr
	open := func(name string) uintptr {
		handle, _ := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if handle != 0 {
			handles = append(handles, handle)
		}
		return handle
	}
	io := &jpegImageIO{}
	loaded := false
	defer func() {
		if !loaded {
			for i := len(handles) - 1; i >= 0; i-- {
				_ = purego.Dlclose(handles[i])
			}
		}
	}()
	cf, cg, imageIO := open("CoreFoundation"), open("CoreGraphics"), open("ImageIO")
	if cf == 0 || cg == 0 || imageIO == 0 {
		return nil
	}

	for _, binding := range []struct {
		library uintptr
		name    string
		target  any
	}{
		{cf, "CFRelease", &io.release},
		{cf, "CFDataCreate", &io.createData},
		{cf, "CFDataCreateWithBytesNoCopy", &io.createDataNoCopy},
		{cf, "CFDataCreateMutable", &io.createMutableData},
		{cf, "CFDataGetBytePtr", &io.dataBytes},
		{cf, "CFDataGetLength", &io.dataLength},
		{cf, "CFNumberCreate", &io.createNumber},
		{cf, "CFStringCreateWithCString", &io.createString},
		{cf, "CFDictionaryCreate", &io.createDictionary},
		{cg, "CGImageGetWidth", &io.imageWidth},
		{cg, "CGImageGetHeight", &io.imageHeight},
		{imageIO, "CGImageSourceCreateWithData", &io.createSource},
		{imageIO, "CGImageSourceCreateThumbnailAtIndex", &io.createThumbnail},
		{imageIO, "CGImageDestinationCreateWithData", &io.createDestination},
		{imageIO, "CGImageDestinationAddImage", &io.addImage},
		{imageIO, "CGImageDestinationFinalize", &io.finalize},
	} {
		addr, err := purego.Dlsym(binding.library, binding.name)
		if err != nil {
			return nil
		}
		purego.RegisterFunc(binding.target, addr)
	}

	// Dlsym returns the address of each exported CF object reference.
	object := func(library uintptr, name string) uintptr {
		addr, err := purego.Dlsym(library, name)
		if err != nil {
			return 0
		}
		return **(**uintptr)(unsafe.Pointer(&addr))
	}
	io.allocatorNull = object(cf, "kCFAllocatorNull")
	io.maxPixelSize = object(imageIO, "kCGImageSourceThumbnailMaxPixelSize")
	io.alwaysGenerate = object(imageIO, "kCGImageSourceCreateThumbnailFromImageAlways")
	io.withTransform = object(imageIO, "kCGImageSourceCreateThumbnailWithTransform")
	io.shouldCache = object(imageIO, "kCGImageSourceShouldCache")
	io.trueValue = object(cf, "kCFBooleanTrue")
	io.falseValue = object(cf, "kCFBooleanFalse")
	io.keyCallbacks, _ = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
	io.valueCallbacks, _ = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
	if io.maxPixelSize == 0 || io.alwaysGenerate == 0 || io.trueValue == 0 || io.keyCallbacks == 0 || io.valueCallbacks == 0 {
		return nil
	}
	const cfStringEncodingUTF8 = 0x08000100
	io.jpegType = io.createString(0, "public.jpeg", cfStringEncodingUTF8)
	if io.jpegType == 0 {
		return nil
	}
	loaded = true
	return io
})

func NativeJPEGThumbnail(data []byte, maxSide int) []byte {
	io := loadJPEGImageIO()
	if io == nil || len(data) == 0 || maxSide <= 0 || maxSide > math.MaxInt32 {
		return nil
	}
	var input uintptr
	if io.allocatorNull != 0 {
		input = io.createDataNoCopy(0, &data[0], len(data), io.allocatorNull)
	} else {
		input = io.createData(0, data, len(data))
	}
	if input == 0 {
		return nil
	}
	defer func() {
		io.release(input)
		runtime.KeepAlive(data)
	}()
	source := io.createSource(input, 0)
	if source == 0 {
		return nil
	}
	defer io.release(source)

	const cfNumberSInt32Type = 3
	side := int32(maxSide)
	size := io.createNumber(0, cfNumberSInt32Type, &side)
	if size == 0 {
		return nil
	}
	defer io.release(size)

	baseKeys := make([]uintptr, 0, 4)
	baseVals := make([]uintptr, 0, 4)
	baseKeys = append(baseKeys, io.maxPixelSize)
	baseVals = append(baseVals, size)
	if io.withTransform != 0 {
		baseKeys = append(baseKeys, io.withTransform)
		baseVals = append(baseVals, io.trueValue)
	}
	if io.shouldCache != 0 && io.falseValue != 0 {
		baseKeys = append(baseKeys, io.shouldCache)
		baseVals = append(baseVals, io.falseValue)
	}

	image := io.thumbnail(source, baseKeys, baseVals)
	if image != 0 && max(io.imageWidth(image), io.imageHeight(image)) < uint(maxSide) {
		io.release(image)
		image = 0
	}
	if image == 0 {
		keys := append(baseKeys, io.alwaysGenerate)
		vals := append(baseVals, io.trueValue)
		image = io.thumbnail(source, keys, vals)
	}
	if image == 0 {
		return nil
	}
	defer io.release(image)

	return io.encodeJPEG(image)
}

func (io *jpegImageIO) encodeJPEG(image uintptr) []byte {
	output := io.createMutableData(0, 0)
	if output == 0 {
		return nil
	}
	defer io.release(output)
	destination := io.createDestination(output, io.jpegType, 1, 0)
	if destination == 0 {
		return nil
	}
	defer io.release(destination)
	io.addImage(destination, image, 0)
	if !io.finalize(destination) {
		return nil
	}
	return bytes.Clone(unsafe.Slice(io.dataBytes(output), io.dataLength(output)))
}

func (io *jpegImageIO) thumbnail(source uintptr, keys, values []uintptr) uintptr {
	options := io.createDictionary(0, keys, values, len(keys), io.keyCallbacks, io.valueCallbacks)
	if options == 0 {
		return 0
	}
	defer io.release(options)
	return io.createThumbnail(source, 0, options)
}

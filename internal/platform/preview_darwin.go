package platform

import (
	"image"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type cgRect struct {
	x, y, w, h float64
}

type previewImageIO struct {
	release             func(object uintptr)
	createData          func(allocator uintptr, data []byte, count int) uintptr
	createDataNoCopy    func(allocator uintptr, bytes *byte, count int, bytesDeallocator uintptr) uintptr
	createNumber        func(allocator uintptr, numberType int, value *int32) uintptr
	createDictionary    func(allocator uintptr, keys, values []uintptr, count int, keyCallbacks, valueCallbacks uintptr) uintptr
	createURL           func(allocator uintptr, path []byte, length int, isDirectory bool) uintptr
	createSource        func(data, options uintptr) uintptr
	createSourceURL     func(url, options uintptr) uintptr
	sourceGetCount      func(source uintptr) uint
	createThumbnail     func(source uintptr, index uint, options uintptr) uintptr
	imageWidth          func(image uintptr) uint
	imageHeight         func(image uintptr) uint
	createColorSpace    func(name uintptr) uintptr
	createDeviceRGB     func() uintptr
	createBitmapContext func(data *byte, width, height, bitsPerComponent, bytesPerRow uint, space uintptr, bitmapInfo uint32) uintptr
	drawImage           func(ctx uintptr, rect cgRect, image uintptr)

	allocatorNull  uintptr
	maxPixelSize   uintptr
	alwaysGenerate uintptr
	withTransform  uintptr
	shouldCache    uintptr
	shouldCacheImm uintptr
	keyCallbacks   uintptr
	valueCallbacks uintptr
	trueValue      uintptr
	falseValue     uintptr
	colorSpace     uintptr
}

var loadPreviewImageIO = sync.OnceValue(func() *previewImageIO {
	var handles []uintptr
	open := func(name string) uintptr {
		handle, _ := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if handle != 0 {
			handles = append(handles, handle)
		}
		return handle
	}
	io := &previewImageIO{}
	loaded := false
	defer func() {
		if !loaded {
			if io.colorSpace != 0 && io.release != nil {
				io.release(io.colorSpace)
			}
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
		{cf, "CFNumberCreate", &io.createNumber},
		{cf, "CFDictionaryCreate", &io.createDictionary},
		{cf, "CFURLCreateFromFileSystemRepresentation", &io.createURL},
		{cg, "CGImageGetWidth", &io.imageWidth},
		{cg, "CGImageGetHeight", &io.imageHeight},
		{cg, "CGColorSpaceCreateWithName", &io.createColorSpace},
		{cg, "CGColorSpaceCreateDeviceRGB", &io.createDeviceRGB},
		{cg, "CGBitmapContextCreate", &io.createBitmapContext},
		{cg, "CGContextDrawImage", &io.drawImage},
		{imageIO, "CGImageSourceCreateWithData", &io.createSource},
		{imageIO, "CGImageSourceCreateWithURL", &io.createSourceURL},
		{imageIO, "CGImageSourceGetCount", &io.sourceGetCount},
		{imageIO, "CGImageSourceCreateThumbnailAtIndex", &io.createThumbnail},
	} {
		addr, err := purego.Dlsym(binding.library, binding.name)
		if err != nil {
			return nil
		}
		purego.RegisterFunc(binding.target, addr)
	}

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
	io.shouldCacheImm = object(imageIO, "kCGImageSourceShouldCacheImmediately")
	io.trueValue = object(cf, "kCFBooleanTrue")
	io.falseValue = object(cf, "kCFBooleanFalse")
	io.keyCallbacks, _ = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
	io.valueCallbacks, _ = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
	if io.maxPixelSize == 0 || io.alwaysGenerate == 0 || io.withTransform == 0 ||
		io.trueValue == 0 || io.keyCallbacks == 0 || io.valueCallbacks == 0 {
		return nil
	}

	if srgbName := object(cg, "kCGColorSpaceSRGB"); srgbName != 0 {
		io.colorSpace = io.createColorSpace(srgbName)
	}
	if io.colorSpace == 0 {
		io.colorSpace = io.createDeviceRGB()
	}
	if io.colorSpace == 0 {
		return nil
	}

	loaded = true
	return io
})

// NativeDecodeRGBA decodes encoded image bytes (JPEG, HEIC, PNG, WebP, TIFF, etc.)
// directly into an upright premultiplied *image.RGBA scaled to at most maxSide
// pixels on the longest edge using macOS Image I/O hardware/SIMD decoders.
// Returns nil if Image I/O cannot decode the input.
func NativeDecodeRGBA(data []byte, maxSide int) *image.RGBA {
	io := loadPreviewImageIO()
	if io == nil || len(data) == 0 || maxSide < 0 || maxSide > math.MaxInt32 {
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
	return io.decode(io.createSource(input, 0), maxSide)
}

// NativeDecodeFileRGBA lets Image I/O downsample directly from a file.
func NativeDecodeFileRGBA(path string, maxSide int) *image.RGBA {
	io := loadPreviewImageIO()
	if io == nil || path == "" || maxSide <= 0 || maxSide > math.MaxInt32 {
		return nil
	}
	url := io.createURL(0, []byte(path), len(path), false)
	if url == 0 {
		return nil
	}
	defer io.release(url)
	return io.decode(io.createSourceURL(url, 0), maxSide)
}

func (io *previewImageIO) decode(source uintptr, maxSide int) *image.RGBA {
	if source == 0 {
		return nil
	}
	defer io.release(source)
	if io.sourceGetCount(source) == 0 {
		return nil
	}

	keys := make([]uintptr, 0, 5)
	vals := make([]uintptr, 0, 5)
	keys = append(keys, io.alwaysGenerate, io.withTransform)
	vals = append(vals, io.trueValue, io.trueValue)
	if io.shouldCache != 0 && io.falseValue != 0 {
		keys = append(keys, io.shouldCache)
		vals = append(vals, io.falseValue)
	}
	if io.shouldCacheImm != 0 && io.falseValue != 0 {
		keys = append(keys, io.shouldCacheImm)
		vals = append(vals, io.falseValue)
	}
	if maxSide > 0 {
		const cfNumberSInt32Type = 3
		side := int32(maxSide)
		size := io.createNumber(0, cfNumberSInt32Type, &side)
		if size == 0 {
			return nil
		}
		defer io.release(size)
		keys = append(keys, io.maxPixelSize)
		vals = append(vals, size)
	}

	opts := io.createDictionary(0, keys, vals, len(keys), io.keyCallbacks, io.valueCallbacks)
	if opts == 0 {
		return nil
	}
	defer io.release(opts)

	cgImg := io.createThumbnail(source, 0, opts)
	if cgImg == 0 {
		return nil
	}
	defer io.release(cgImg)

	w, h := int(io.imageWidth(cgImg)), int(io.imageHeight(cgImg))
	if w <= 0 || h <= 0 || w > 32768 || h > 32768 {
		return nil
	}

	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	// kCGImageAlphaPremultipliedLast (1) | kCGBitmapByteOrder32Big (4 << 12)
	// lays out bytes in memory as R, G, B, A matching Go's *image.RGBA.
	const bitmapInfo = 1 | (4 << 12)
	ctx := io.createBitmapContext(&rgba.Pix[0], uint(w), uint(h), 8, uint(rgba.Stride), io.colorSpace, bitmapInfo)
	if ctx == 0 {
		return nil
	}
	io.drawImage(ctx, cgRect{w: float64(w), h: float64(h)}, cgImg)
	io.release(ctx)
	runtime.KeepAlive(rgba)
	return rgba
}

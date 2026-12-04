package platform

import (
	"context"
	"errors"
	"io"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

const (
	photoResourceImage = 1 // PHAssetResourceTypePhoto
	photoResourceVideo = 2 // PHAssetResourceTypeVideo
)

func ReadSystemPhotoOriginal(ctx context.Context, id string, receive ReceivePhotoOriginal) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resource, name, err := originalPhotoResource(id)
	if err != nil {
		return err
	}
	defer func() {
		defer withMediaPool()()
		mediaSend(resource, "release")
	}()
	return receive(name, func(dst io.Writer) error {
		return writePhotoResource(ctx, resource, dst)
	})
}

// ClipboardChangeCount lets a background copy preserve any newer clipboard contents.
// Call it on the UI thread.
func ClipboardChangeCount() int64 {
	defer withMediaPool()()
	pasteboard := mediaSend(mediaClass("NSPasteboard"), "generalPasteboard")
	return objc.Send[int64](pasteboard, mediaSEL("changeCount"))
}

func originalPhotoResource(id string) (objc.ID, string, error) {
	defer withMediaPool()()
	if err := systemPhotosStatus(); err != nil {
		return 0, "", err
	}
	asset := mediaSend(photoObjects("PHAsset", "fetchAssetsWithLocalIdentifiers:options:", id), "firstObject")
	if asset == 0 || objc.Send[bool](asset, mediaSEL("isHidden")) {
		return 0, "", errors.New("此项目已从照片图库移除或不可访问")
	}
	want := int64(photoResourceImage)
	if objc.Send[int64](asset, mediaSEL("mediaType")) == photoMediaVideo {
		want = photoResourceVideo
	}
	resources := mediaSend(mediaClass("PHAssetResource"), "assetResourcesForAsset:", asset)
	for i, count := uint64(0), objc.Send[uint64](resources, mediaSEL("count")); i < count; i++ {
		resource := mediaSend(resources, "objectAtIndex:", i)
		if objc.Send[int64](resource, mediaSEL("type")) != want {
			continue
		}
		name := mediaText(mediaSend(resource, "originalFilename"))
		if objc.Send[bool](resource, mediaSEL("respondsToSelector:"), mediaSEL("filename")) {
			if filename := mediaText(mediaSend(resource, "filename")); filename != "" {
				name = filename
			}
		}
		return mediaSend(resource, "retain"), name, nil
	}
	return 0, "", errors.New("照片图库未提供此项目的原始文件")
}

func writePhotoResource(ctx context.Context, resource objc.ID, dst io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Serialize cancellation with any in-flight write before the caller closes dst.
	var mu sync.Mutex
	var finished bool
	reply := make(chan error, 1)
	dataHandler := objc.NewBlock(func(_ objc.Block, data objc.ID) {
		mu.Lock()
		defer mu.Unlock()
		if finished || ctx.Err() != nil {
			return
		}
		length := objc.Send[uint64](data, mediaSEL("length"))
		if length == 0 {
			return
		}
		bytes := objc.Send[*byte](data, mediaSEL("bytes"))
		n, err := dst.Write(unsafe.Slice(bytes, length))
		if err == nil && uint64(n) != length {
			err = io.ErrShortWrite
		}
		if err != nil {
			finished = true
			reply <- err
		}
	})
	defer dataHandler.Release()
	completion := objc.NewBlock(func(_ objc.Block, failure objc.ID) {
		mu.Lock()
		defer mu.Unlock()
		if finished {
			return
		}
		finished = true
		var err error
		if failure != 0 {
			err = mediaError(failure, "照片图库无法读取此项目的原始文件")
		}
		reply <- err
	})
	defer completion.Release()
	manager, request := startPhotoResourceRequest(resource, dataHandler, completion)
	if request == 0 {
		mu.Lock()
		finished = true
		mu.Unlock()
		return errors.New("照片图库无法开始读取原始文件")
	}
	var err error
	select {
	case err = <-reply:
	case <-ctx.Done():
		mu.Lock()
		finished = true
		mu.Unlock()
		err = ctx.Err()
	}
	if err != nil {
		defer withMediaPool()()
		mediaSend(manager, "cancelDataRequest:", request)
	}
	return err
}

func startPhotoResourceRequest(resource objc.ID, dataHandler, completion objc.Block) (objc.ID, int32) {
	defer withMediaPool()()
	manager := mediaSend(mediaClass("PHAssetResourceManager"), "defaultManager")
	options := mediaSend(mediaClass("PHAssetResourceRequestOptions"), "new")
	defer mediaSend(options, "release")
	mediaSend(options, "setNetworkAccessAllowed:", true)
	request := objc.Send[int32](manager, mediaSEL("requestDataForAssetResource:options:dataReceivedHandler:completionHandler:"),
		resource, options, dataHandler, completion)
	return manager, request
}

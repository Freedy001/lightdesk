package platform

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"
)

const (
	photoAccessReadWrite  = 2
	photoNotDetermined    = 0
	photoRestricted       = 1
	photoDenied           = 2
	photoAuthorized       = 3
	photoLimited          = 4
	photoMediaImage       = 1
	photoMediaVideo       = 2
	photoAlbumType        = 1
	photoSmartAlbumType   = 2
	photoFavoritesSubtype = 203
)

var photosFramework = sync.OnceValue(func() uintptr { return mediaFramework("Photos") })

func photoLibraryClass() (objc.ID, error) {
	if photosFramework() == 0 {
		return 0, errMediaUnavailable
	}
	library := mediaClass("PHPhotoLibrary")
	bundle := mediaSend(mediaClass("NSBundle"), "mainBundle")
	extension := mediaText(mediaSend(mediaSend(bundle, "bundleURL"), "pathExtension"))
	usage := mediaSend(bundle, "objectForInfoDictionaryKey:", mediaString("NSPhotoLibraryUsageDescription"))
	if extension != "app" || usage == 0 {
		return 0, errors.New("请从打包后的 Lightdesk.app 打开系统照片图库")
	}
	return library, nil
}

func photoAuthorizationStatus(library objc.ID) int64 {
	return objc.Send[int64](library, mediaSEL("authorizationStatusForAccessLevel:"), int64(photoAccessReadWrite))
}

func photoAuthorizationError(status int64) error {
	switch status {
	case photoAuthorized, photoLimited:
		return nil
	case photoDenied:
		return errors.New("照片访问已被拒绝。可在系统设置 → 隐私与安全性 → 照片中允许 Lightdesk 访问")
	case photoRestricted:
		return errors.New("系统限制了 Lightdesk 访问照片")
	default:
		return errors.New("尚未授权访问系统照片图库")
	}
}

func askPhotoAuthorization() (<-chan int64, error) {
	defer withMediaPool()()
	library, err := photoLibraryClass()
	if err != nil {
		return nil, err
	}
	reply := make(chan int64, 1)
	status := photoAuthorizationStatus(library)
	if status != photoNotDetermined {
		reply <- status
		return reply, nil
	}
	block := objc.NewBlock(func(_ objc.Block, status int64) { reply <- status })
	mediaSend(library, "requestAuthorizationForAccessLevel:handler:", int64(photoAccessReadWrite), block)
	block.Release()
	return reply, nil
}

func AuthorizeSystemPhotos(ctx context.Context) error {
	reply, err := askPhotoAuthorization()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case status := <-reply:
		if err := photoAuthorizationError(status); err != nil {
			return err
		}
		return SystemPhotosStatus()
	}
}

func SystemPhotosStatus() error {
	defer withMediaPool()()
	return systemPhotosStatus()
}

func systemPhotosStatus() error {
	library, err := photoLibraryClass()
	if err != nil {
		return err
	}
	if err := photoAuthorizationError(photoAuthorizationStatus(library)); err != nil {
		return err
	}
	shared := mediaSend(library, "sharedPhotoLibrary")
	if shared == 0 {
		return errors.New("系统照片图库不可用")
	}
	if reason := mediaSend(shared, "unavailabilityReason"); reason != 0 {
		return fmt.Errorf("系统照片图库不可用 · %w", mediaError(reason, "请在「照片」中检查图库"))
	}
	return nil
}

var photoObservers sync.Map

var photoObserverClass = sync.OnceValues(func() (objc.Class, error) {
	changed := func(self objc.ID, _ objc.SEL, _ objc.ID) {
		if ch, ok := photoObservers.Load(self); ok {
			select {
			case ch.(chan<- struct{}) <- struct{}{}:
			default:
			}
		}
	}
	protocols := []*objc.Protocol{
		objc.GetProtocol("PHPhotoLibraryChangeObserver"),
		objc.GetProtocol("PHPhotoLibraryAvailabilityObserver"),
	}
	return objc.RegisterClass("LightdeskPhotoLibraryObserver", objc.GetClass("NSObject"), protocols, nil, []objc.MethodDef{
		{Cmd: mediaSEL("photoLibraryDidChange:"), Fn: changed},
		{Cmd: mediaSEL("photoLibraryDidBecomeUnavailable:"), Fn: changed},
	})
})

func ObserveSystemPhotos(changed chan<- struct{}) (func(), error) {
	defer withMediaPool()()
	if err := systemPhotosStatus(); err != nil {
		return nil, err
	}
	class, err := photoObserverClass()
	if err != nil {
		return nil, err
	}
	observer := mediaSend(objc.ID(class), "new")
	library := mediaSend(mediaClass("PHPhotoLibrary"), "sharedPhotoLibrary")
	photoObservers.Store(observer, changed)
	mediaSend(library, "registerChangeObserver:", observer)
	mediaSend(library, "registerAvailabilityObserver:", observer)
	return func() {
		defer withMediaPool()()
		photoObservers.Delete(observer)
		mediaSend(library, "unregisterAvailabilityObserver:", observer)
		mediaSend(library, "unregisterChangeObserver:", observer)
		mediaSend(observer, "release")
	}, nil
}

func photoObjects(class, selector, id string) objc.ID {
	ids := mediaSend(mediaClass("NSArray"), "arrayWithObject:", mediaString(id))
	return mediaSend(mediaClass(class), selector, ids, objc.ID(0))
}

func photoDate(date objc.ID) time.Time {
	if date == 0 {
		return time.Time{}
	}
	seconds, fraction := math.Modf(objc.Send[float64](date, mediaSEL("timeIntervalSince1970")))
	return time.Unix(int64(seconds), int64(fraction*1e9))
}

func ReadSystemPhotos(ctx context.Context, album string, includeLibrary bool) (SystemPhotosSnapshot, error) {
	defer withMediaPool()()
	if err := ctx.Err(); err != nil {
		return SystemPhotosSnapshot{}, err
	}
	if err := systemPhotosStatus(); err != nil {
		return SystemPhotosSnapshot{}, err
	}
	library := mediaClass("PHPhotoLibrary")
	fullAccess := photoAuthorizationStatus(library) == photoAuthorized
	result := SystemPhotosSnapshot{Album: album}
	collections := mediaClass("PHAssetCollection")
	var selected objc.ID
	addAlbums := func(collections objc.ID, favorite bool) error {
		for i, count := uint64(0), objc.Send[uint64](collections, mediaSEL("count")); i < count; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			collection := mediaSend(collections, "objectAtIndex:", i)
			id := mediaText(mediaSend(collection, "localIdentifier"))
			title := mediaText(mediaSend(collection, "localizedTitle"))
			if favorite {
				title = "收藏"
			} else if title == "" {
				title = "未命名相簿"
			}
			result.Albums = append(result.Albums, SystemAlbum{ID: id, Title: title, Favorite: favorite})
			if id == album {
				selected = collection
			}
		}
		return nil
	}
	selector := "fetchAssetCollectionsWithType:subtype:options:"
	if err := addAlbums(mediaSend(collections, selector, int64(photoSmartAlbumType), int64(photoFavoritesSubtype), objc.ID(0)), true); err != nil {
		return SystemPhotosSnapshot{}, err
	}
	if err := addAlbums(mediaSend(collections, selector, int64(photoAlbumType), int64(math.MaxInt64), objc.ID(0)), false); err != nil {
		return SystemPhotosSnapshot{}, err
	}

	assets := mediaClass("PHAsset")
	var err error
	if selected != 0 {
		fetched := mediaSend(assets, "fetchAssetsInAssetCollection:options:", selected, objc.ID(0))
		result.Assets, err = readPhotoAssets(ctx, fetched)
		if err != nil {
			return SystemPhotosSnapshot{}, err
		}
	} else {
		result.Album = ""
	}
	if includeLibrary || selected == 0 {
		fetched := mediaSend(assets, "fetchAssetsWithOptions:", objc.ID(0))
		result.LibraryAssets, err = readPhotoAssets(ctx, fetched)
		if err != nil {
			return SystemPhotosSnapshot{}, err
		}
	}
	if selected == 0 {
		result.Assets = result.LibraryAssets
	}
	result.Complete = result.LibraryAssets != nil && fullAccess && photoAuthorizationStatus(library) == photoAuthorized
	return result, systemPhotosStatus()
}

func readPhotoAssets(ctx context.Context, fetched objc.ID) ([]SystemPhoto, error) {
	if fetched == 0 {
		return nil, errors.New("无法读取系统照片图库")
	}
	count := objc.Send[uint64](fetched, mediaSEL("count"))
	assets := make([]SystemPhoto, 0, count)
	// Drain intermediate Cocoa values in batches on large libraries.
	for start := uint64(0); start < count; start += 256 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		func() {
			defer withMediaPool()()
			for i := start; i < min(count, start+256); i++ {
				asset := mediaSend(fetched, "objectAtIndex:", i)
				kind := objc.Send[int64](asset, mediaSEL("mediaType"))
				if kind != photoMediaVideo && kind != photoMediaImage {
					continue
				}
				p := SystemPhoto{
					ID:       mediaText(mediaSend(asset, "localIdentifier")),
					Created:  photoDate(mediaSend(asset, "creationDate")),
					Modified: photoDate(mediaSend(asset, "modificationDate")),
					Video:    kind == photoMediaVideo,
					Width:    int(objc.Send[int64](asset, mediaSEL("pixelWidth"))),
					Height:   int(objc.Send[int64](asset, mediaSEL("pixelHeight"))),
				}
				if p.Video {
					p.Duration = objc.Send[float64](asset, mediaSEL("duration"))
				}
				assets = append(assets, p)
			}
		}()
	}
	return assets, ctx.Err()
}

type photoRequestResult struct {
	object objc.ID
	err    error
}

type photoResultKeys struct{ canceled, degraded, failure objc.ID }

var loadPhotoResultKeys = sync.OnceValue(func() photoResultKeys {
	h := photosFramework()
	return photoResultKeys{
		canceled: mediaObjectSymbol(h, "PHImageCancelledKey"),
		degraded: mediaObjectSymbol(h, "PHImageResultIsDegradedKey"),
		failure:  mediaObjectSymbol(h, "PHImageErrorKey"),
	}
})

func startPhotoRequest(id string, size int, video bool, progress, completion objc.Block) (objc.ID, int32, error) {
	defer withMediaPool()()
	if err := systemPhotosStatus(); err != nil {
		return 0, 0, err
	}
	asset := mediaSend(photoObjects("PHAsset", "fetchAssetsWithLocalIdentifiers:options:", id), "firstObject")
	if asset == 0 || objc.Send[bool](asset, mediaSEL("isHidden")) {
		return 0, 0, errors.New("此项目已从照片图库移除或不可访问")
	}
	manager := mediaSend(mediaClass("PHImageManager"), "defaultManager")
	if manager == 0 {
		return 0, 0, errors.New("照片图库无法提供媒体")
	}
	optionsClass := "PHImageRequestOptions"
	if video {
		optionsClass = "PHVideoRequestOptions"
	}
	options := mediaSend(mediaClass(optionsClass), "new")
	defer mediaSend(options, "release")
	mediaSend(options, "setVersion:", int64(0)) // Current edited version.
	mediaSend(options, "setNetworkAccessAllowed:", true)
	if progress != 0 {
		mediaSend(options, "setProgressHandler:", progress)
	}
	if video {
		request := objc.Send[int32](manager, mediaSEL("requestPlayerItemForVideo:options:resultHandler:"), asset, options, completion)
		return manager, request, nil
	}
	mediaSend(options, "setDeliveryMode:", int64(1)) // High quality, final result only.
	mediaSend(options, "setResizeMode:", int64(2))   // Exact aspect-fit target.
	target := mediaSize{float64(size), float64(size)}
	request := objc.Send[int32](manager, mediaSEL("requestImageForAsset:targetSize:contentMode:options:resultHandler:"),
		asset, target, int64(0), options, completion)
	return manager, request, nil
}

// requestPhotoObject returns an owned object. PhotoKit may call back before
// returning a request ID, after cancellation, or not at all on cancellation.
func requestPhotoObject(ctx context.Context, id string, size int, video bool, progress func(float64)) (objc.ID, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var mu sync.Mutex
	settled := false
	reply := make(chan photoRequestResult, 1)
	block := objc.NewBlock(func(_ objc.Block, object, info objc.ID) {
		mu.Lock()
		defer mu.Unlock()
		if settled || ctx.Err() != nil {
			return
		}
		keys := loadPhotoResultKeys()
		flag := func(key objc.ID) bool {
			return key != 0 && objc.Send[bool](mediaSend(info, "objectForKey:", key), mediaSEL("boolValue"))
		}
		failure := objc.ID(0)
		if keys.failure != 0 {
			failure = mediaSend(info, "objectForKey:", keys.failure)
		}
		var err error
		switch {
		case flag(keys.canceled):
			err = errors.New("照片图库已取消加载")
		case failure != 0:
			err = mediaError(failure, "照片图库无法加载此项目")
		case flag(keys.degraded):
			return
		case object == 0:
			err = errors.New("照片图库无法加载此项目，请检查网络后重试")
		}
		settled = true
		if err != nil {
			object = 0
		}
		reply <- photoRequestResult{object: mediaSend(object, "retain"), err: err}
	})
	defer block.Release()
	var progressBlock objc.Block
	if progress != nil {
		progressBlock = objc.NewBlock(func(_ objc.Block, fraction float64, _ objc.ID, stop *bool, _ objc.ID) {
			if ctx.Err() != nil {
				if stop != nil {
					*stop = true
				}
				return
			}
			progress(fraction)
		})
		defer progressBlock.Release()
	}
	manager, request, err := startPhotoRequest(id, size, video, progressBlock, block)
	if err != nil {
		return 0, err
	}
	select {
	case r := <-reply:
		if ctx.Err() != nil {
			mediaSend(r.object, "release")
			return 0, ctx.Err()
		}
		return r.object, r.err
	case <-ctx.Done():
		mu.Lock()
		settled = true
		select {
		case r := <-reply:
			mediaSend(r.object, "release")
		default:
		}
		mu.Unlock()
		defer withMediaPool()()
		mediaSend(manager, "cancelImageRequest:", request)
		return 0, ctx.Err()
	}
}

func SystemPhotoImage(ctx context.Context, id string, side int, progress func(float64)) ([]byte, error) {
	image, err := requestPhotoObject(ctx, id, side, false, progress)
	if err != nil {
		return nil, err
	}
	defer withMediaPool()()
	defer mediaSend(image, "release")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	io := loadJPEGImageIO()
	if io == nil {
		return nil, errMediaUnavailable
	}
	cgImage := mediaSend(image, "CGImageForProposedRect:context:hints:", uintptr(0), objc.ID(0), objc.ID(0))
	if cgImage != 0 {
		if data := io.encodeJPEG(uintptr(cgImage)); len(data) > 0 {
			return data, ctx.Err()
		}
	}
	return nil, errors.New("无法解码照片图库图像")
}

func SystemPhotoVideo(ctx context.Context, id string, progress func(float64)) (*VideoItem, error) {
	if avFoundation() == 0 {
		return nil, errMediaUnavailable
	}
	item, err := requestPhotoObject(ctx, id, 0, true, progress)
	if err != nil {
		return nil, err
	}
	return &VideoItem{item: item}, nil
}

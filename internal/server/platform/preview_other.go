//go:build !darwin

package platform

import "image"

func NativeDecodeRGBA(_ []byte, _ int) *image.RGBA { return nil }

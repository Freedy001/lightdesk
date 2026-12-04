//go:build !darwin

package platform

func NativeJPEGThumbnail(_ []byte, _ int) []byte { return nil }

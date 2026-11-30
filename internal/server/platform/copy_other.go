//go:build !darwin

package platform

func CopyPasses(_ string) int64 { return 1 }

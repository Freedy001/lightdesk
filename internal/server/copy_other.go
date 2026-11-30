//go:build !darwin

package server

func copyPasses(_ string) int64 { return 1 }

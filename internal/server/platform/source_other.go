//go:build !darwin

package platform

import "io/fs"

func SourceIdentity(root string, _ fs.FileInfo) string { return "path:" + root }

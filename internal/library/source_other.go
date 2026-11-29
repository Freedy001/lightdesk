//go:build !darwin

package library

import "io/fs"

func sourceIdentity(root string, _ fs.FileInfo) string { return "path:" + root }

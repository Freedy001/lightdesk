//go:build !darwin

package server

import "io/fs"

func sourceIdentity(root string, _ fs.FileInfo) string { return "path:" + root }

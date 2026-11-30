//go:build !darwin

package platform

import "os"

func TrashFile(path string) (string, error) {
	return "", os.RemoveAll(path)
}

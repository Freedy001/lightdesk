//go:build !darwin && !linux && !windows

package platform

import (
	"errors"
	"os"
)

func RenameDirNoReplace(from, to string) error {
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: errors.ErrUnsupported}
}

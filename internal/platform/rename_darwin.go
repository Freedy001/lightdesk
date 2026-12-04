package platform

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func RenameDirNoReplace(from, to string) error {
	err := unix.RenamexNp(from, to, unix.RENAME_EXCL)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		return renameDirWithReservation(from, to)
	}
	return err
}

func renameDirWithReservation(from, to string) error {
	// Volumes such as exFAT may lack RENAME_EXCL. Reserve the destination
	// with mkdir so an existing file, directory or symlink is left alone.
	if err := os.Mkdir(to, 0700); err != nil {
		return err
	}
	reserved, err := os.Lstat(to)
	if err != nil {
		return err
	}
	if !reserved.IsDir() {
		return os.ErrExist
	}
	// POSIX rename can replace our own empty directory. os.Rename rejects it.
	err = unix.Rename(from, to)
	if err == nil {
		return nil
	}
	if current, statErr := os.Lstat(to); statErr == nil && os.SameFile(reserved, current) {
		if cleanupErr := unix.Rmdir(to); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
			err = errors.Join(err, &os.PathError{Op: "rmdir", Path: to, Err: cleanupErr})
		}
	}
	if errors.Is(err, unix.ENOTEMPTY) {
		return os.ErrExist
	}
	return err
}

package library

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

func resolveCopyDestination(dest string) (string, error) {
	dest, err := filepath.Abs(dest)
	if err != nil {
		return "", err
	}
	dest, err = filepath.EvalSymlinks(dest)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(dest); err != nil || !st.IsDir() {
		return "", errors.New("复制目标必须是已有文件夹")
	}
	return dest, nil
}

func copyTargetDirectory(dest, date string, byDate bool) (string, error) {
	target := dest
	if byDate {
		target = filepath.Join(dest, date)
	}
	if !inside(dest, target) {
		return "", errors.New("日期子文件夹不在复制目标内")
	}
	if err := os.MkdirAll(target, 0755); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !inside(dest, real) {
		return "", errors.New("目标包含指向其他目录的符号链接")
	}
	return real, nil
}

func publishCopy(ctx context.Context, staged, final string, modified time.Time, buf []byte, advance func(int)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !modified.IsZero() {
		if err := os.Chtimes(staged, time.Now(), modified); err != nil {
			return err
		}
	}
	// Publish the completed file atomically when the volume supports hard links.
	if err := os.Link(staged, final); err == nil || os.IsExist(err) {
		return err
	}
	// FAT/exFAT require exclusive creation and cleanup on an incomplete copy.
	in, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(final, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		out.Close()
		if !complete {
			os.Remove(final)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, re := in.Read(buf)
		if n > 0 {
			wn, we := out.Write(buf[:n])
			if we != nil {
				return we
			}
			if wn != n {
				return io.ErrShortWrite
			}
			advance(wn)
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return re
		}
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if !modified.IsZero() {
		if err := os.Chtimes(final, time.Now(), modified); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	complete = true
	return nil
}

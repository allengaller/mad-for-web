package indexer

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// writeFileAtomic writes path via a same-directory temp file + rename so a
// crash or kill never leaves a half-written artifact behind.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	err = os.Rename(tmp, path)
	if err == nil {
		cleanup = false
		return nil
	}
	if runtime.GOOS != "windows" {
		return err
	}
	// Windows 不允许 rename 覆盖已存在目标：先移除再重试
	if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
		return err
	}
	for i := 0; i < 3; i++ {
		if err = os.Rename(tmp, path); err == nil {
			cleanup = false
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

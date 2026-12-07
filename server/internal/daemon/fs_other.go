//go:build !unix

package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	noFollowNonblockFlags  = 0
	noFollowDirectoryFlags = 0
)

// syncDirectory does nothing here: Windows refuses to flush a directory
// handle, and the renamed file was flushed before the rename.
func syncDirectory(string) error {
	return nil
}

func directoryIdentity(path string, _ os.FileInfo) string {
	return path
}

func lockDaemon(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0600)
}

func openBrowseDirectory(ctx context.Context, base, rel string) (*os.File, error) {
	info, err := os.Lstat(base)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("not a directory")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if rel == "." {
		return root.Open(".")
	}
	cur := "."
	for component := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur = filepath.Join(cur, component)
		entry, err := root.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if entry.Mode()&os.ModeSymlink != 0 || !entry.IsDir() {
			return nil, errors.New("not a directory")
		}
	}
	return root.Open(cur)
}

//go:build unix

package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	noFollowNonblockFlags  = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	noFollowDirectoryFlags = syscall.O_NOFOLLOW | syscall.O_DIRECTORY
)

// syncDirectory makes a rename inside dir durable.
func syncDirectory(dir string) error {
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

func directoryIdentity(path string, info os.FileInfo) string {
	if info != nil && info.IsDir() {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			return fmt.Sprintf("fsid:%d:%d", stat.Dev, stat.Ino)
		}
	}
	return path
}

func lockDaemon(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another Baton daemon holds daemon.lock")
		}
		return nil, fmt.Errorf("lock daemon: %w", err)
	}
	// Closing the descriptor also releases the flock.
	return file, nil
}

func openBrowseDirectory(ctx context.Context, base, rel string) (*os.File, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC
	dir, err := os.OpenFile(base, flags, 0)
	if err != nil || rel == "." {
		return dir, err
	}
	for component := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if err := ctx.Err(); err != nil {
			dir.Close()
			return nil, err
		}
		fd, err := unix.Openat(int(dir.Fd()), component, flags, 0)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = os.NewFile(uintptr(fd), component)
	}
	return dir, nil
}

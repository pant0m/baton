package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/google/uuid"
)

var ErrInvalidKey = errors.New("invalid attachment storage key")

type Local struct {
	dir string
}

func NewLocal(dir string) (*Local, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Local{dir: dir}, nil
}

func (s *Local) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	ws, path, err := localPath(ctx, key)
	if err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	if err := root.MkdirAll(ws, 0700); err != nil {
		return 0, err
	}
	// A predictable temporary path lets the orphan sweep remove interrupted writes.
	tmp := path + ".upload"
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	defer root.Remove(tmp)
	n, writeErr := io.Copy(file, cancellableReader{ctx, r})
	if writeErr == nil && ctx.Err() == nil {
		if err := file.Sync(); err != nil {
			writeErr = fmt.Errorf("sync attachment file: %w", err)
		}
	}
	if err := errors.Join(writeErr, file.Close(), ctx.Err()); err != nil {
		return n, err
	}
	if err := root.Rename(tmp, path); err != nil {
		return n, err
	}
	if err := syncAttachmentDirectory(root, ws); err != nil {
		return n, errors.Join(fmt.Errorf("sync attachment directory: %w", err), root.Remove(path))
	}
	return n, nil
}

func syncAttachmentDirectory(root *os.Root, ws string) error {
	// Windows does not expose directory fsync through os.File.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := root.Open(ws)
	if err != nil {
		return err
	}
	syncErr := dir.Sync()
	// Some filesystems reject fsync on directory descriptors.
	if errors.Is(syncErr, syscall.EINVAL) || errors.Is(syncErr, syscall.ENOTSUP) || errors.Is(syncErr, syscall.EOPNOTSUPP) {
		syncErr = nil
	}
	return errors.Join(syncErr, dir.Close())
}

func (s *Local) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	_, path, err := localPath(ctx, key)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(path)
}

func (s *Local) Delete(ctx context.Context, key string) error {
	_, path, err := localPath(ctx, key)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	remove := func(name string) error {
		err := root.Remove(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return errors.Join(remove(path), remove(path+".upload"))
}

func localPath(ctx context.Context, key string) (string, string, error) {
	ws, id, ok := strings.Cut(key, "/")
	if !ok || !canonicalUUID(ws) || !canonicalUUID(id) {
		return "", "", ErrInvalidKey
	}
	return ws, filepath.Join(ws, id), ctx.Err()
}

func canonicalUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && value == id.String()
}

type cancellableReader struct {
	ctx context.Context
	io.Reader
}

func (r cancellableReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

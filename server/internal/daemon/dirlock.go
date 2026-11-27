package daemon

import (
	"container/list"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

type DirLocks struct {
	mu     sync.Mutex
	queues map[string]*list.List
}

func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return resolvePath(abs), nil
}

func resolvePath(abs string) string {
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs
	}
	if _, err := os.Lstat(abs); errors.Is(err, os.ErrNotExist) {
		return filepath.Join(resolvePath(parent), filepath.Base(abs))
	}
	return abs
}

func (l *DirLocks) Acquire(ctx context.Context, path string) (func(), error) {
	key, err := canonicalPath(path)
	if err != nil {
		return nil, err
	}
	return l.acquire(ctx, key)
}

func (l *DirLocks) acquire(ctx context.Context, key string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	if l.queues == nil {
		l.queues = make(map[string]*list.List)
	}
	queue := l.queues[key]
	if queue == nil {
		queue = list.New()
		l.queues[key] = queue
	}
	ready := make(chan struct{})
	entry := queue.PushBack(ready)
	if queue.Front() == entry {
		close(ready)
	}
	l.mu.Unlock()

	release := sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		first := queue.Front() == entry
		queue.Remove(entry)
		if queue.Len() == 0 {
			delete(l.queues, key)
		} else if first {
			close(queue.Front().Value.(chan struct{}))
		}
	})
	select {
	case <-ctx.Done():
	case <-ready:
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

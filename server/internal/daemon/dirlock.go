package daemon

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"github.com/google/uuid"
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

func directoryIdentity(path string, info os.FileInfo) string {
	if info != nil && info.IsDir() {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			return fmt.Sprintf("fsid:%d:%d", stat.Dev, stat.Ino)
		}
	}
	return path
}

func directoryKey(path string) (string, error) {
	canonical, err := canonicalPath(path)
	if err != nil {
		return "", err
	}
	info, _ := os.Stat(canonical)
	return directoryIdentity(canonical, info), nil
}

func (l *DirLocks) Acquire(ctx context.Context, path string) (func(), error) {
	key, err := directoryKey(path)
	if err != nil {
		return nil, err
	}
	return l.acquire(ctx, key)
}

type directoryLocks map[string]func()

func (held directoryLocks) release() {
	for _, unlock := range held {
		unlock()
	}
}

func (l *DirLocks) AcquireMany(ctx context.Context, paths ...string) (func(), error) {
	keys := make([]string, 0, len(paths))
	for _, path := range paths {
		key, err := directoryKey(path)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	held, err := l.acquireMany(ctx, keys...)
	if err != nil {
		return nil, err
	}
	return held.release, nil
}

func (l *DirLocks) acquireMany(ctx context.Context, keys ...string) (directoryLocks, error) {
	slices.Sort(keys)
	held := make(directoryLocks, len(keys))
	for _, key := range slices.Compact(keys) {
		unlock, err := l.acquire(ctx, key)
		if err != nil {
			held.release()
			return nil, err
		}
		held[key] = unlock
	}
	return held, nil
}

type directoryWaitKey struct{}

type directoryWait struct {
	runID  uuid.UUID
	report func(waiting bool, blocker uuid.UUID)
}

func withDirectoryWait(ctx context.Context, runID uuid.UUID, report func(bool, uuid.UUID)) context.Context {
	return context.WithValue(ctx, directoryWaitKey{}, directoryWait{runID: runID, report: report})
}

type directoryEntry struct {
	runID    uuid.UUID
	released chan struct{}
}

func (l *DirLocks) acquire(ctx context.Context, key string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wait, _ := ctx.Value(directoryWaitKey{}).(directoryWait)
	l.mu.Lock()
	if l.queues == nil {
		l.queues = make(map[string]*list.List)
	}
	queue := l.queues[key]
	if queue == nil {
		queue = list.New()
		l.queues[key] = queue
	}
	acquisition := directoryEntry{runID: wait.runID, released: make(chan struct{})}
	entry := queue.PushBack(acquisition)
	l.mu.Unlock()

	release := sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		queue.Remove(entry)
		close(acquisition.released)
		if queue.Len() == 0 {
			delete(l.queues, key)
		}
	})
	var reported *directoryEntry
	for ctx.Err() == nil {
		l.mu.Lock()
		front := queue.Front()
		holder := front.Value.(directoryEntry)
		l.mu.Unlock()
		if front == entry {
			if reported != nil {
				wait.report(false, uuid.Nil)
			}
			if ctx.Err() == nil {
				return release, nil
			}
			break
		}
		if wait.report != nil && (reported == nil || holder.released != reported.released) {
			wait.report(true, holder.runID)
			reported = &holder
		}
		select {
		case <-ctx.Done():
		case <-holder.released:
		}
	}
	release()
	return nil, ctx.Err()
}

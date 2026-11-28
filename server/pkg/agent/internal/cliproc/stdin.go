package cliproc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// ErrStdinDone reports that the pipe's owner stopped accepting writes.
var ErrStdinDone = errors.New("stdin pipe is done")

// StdinPipe is a child's stdin that carries newline-delimited JSON frames.
// Writes are serialized, a context can interrupt a blocked write, and a frame
// cut short marks the stream broken because every later frame would be
// misread.
type StdinPipe struct {
	reader    *os.File
	writer    *os.File
	slot      chan struct{}
	done      <-chan struct{}
	onBroken  func()
	closeOnce sync.Once
	closed    atomic.Bool
}

// NewStdinPipe opens a pipe for Spec.StdinFile. done, when not nil, ends
// waits for the writer slot. onBroken, when not nil, runs after a partial
// frame or when an interrupted write could not be unblocked by a deadline.
func NewStdinPipe(done <-chan struct{}, onBroken func()) (*StdinPipe, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	if onBroken == nil {
		onBroken = func() {}
	}
	return &StdinPipe{reader: reader, writer: writer, slot: make(chan struct{}, 1), done: done, onBroken: onBroken}, nil
}

// Reader is the child's end of the pipe. cliproc.Start closes it.
func (p *StdinPipe) Reader() *os.File { return p.reader }

// Close closes the parent's end once; the child then reads EOF.
func (p *StdinPipe) Close() {
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		_ = p.writer.Close()
	})
}

// Closed reports whether Close has run.
func (p *StdinPipe) Closed() bool { return p.closed.Load() }

// Busy reports whether a writer holds the slot.
func (p *StdinPipe) Busy() bool { return len(p.slot) != 0 }

// Lock acquires the writer slot. Callers that check state before writing
// hold it so no other frame interleaves.
func (p *StdinPipe) Lock(ctx context.Context) error {
	select {
	case p.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return ErrStdinDone
	}
}

func (p *StdinPipe) Unlock() { <-p.slot }

// WriteFrame writes one frame while the caller holds the slot. interrupted
// reports that ctx ended during the write, which then fails with ctx.Err().
func (p *StdinPipe) WriteFrame(ctx context.Context, frame []byte) (n int, interrupted bool, err error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		if p.writer.SetWriteDeadline(time.Now()) != nil {
			// Without deadline support only closing the pipe unblocks the write.
			p.Close()
			p.onBroken()
		}
	})
	n, err = p.writer.Write(frame)
	interrupted = !stop()
	if interrupted {
		<-stopped
		_ = p.writer.SetWriteDeadline(time.Time{})
	}
	if n > 0 && n < len(frame) {
		p.onBroken()
	}
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return n, interrupted, err
}

// WriteJSON marshals a value, appends LF, and writes it as one frame.
func (p *StdinPipe) WriteJSON(ctx context.Context, value any) (int, error) {
	frame, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	if err := p.Lock(ctx); err != nil {
		return 0, err
	}
	defer p.Unlock()
	n, _, err := p.WriteFrame(ctx, append(frame, '\n'))
	return n, err
}

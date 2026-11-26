// Package storage defines the file store behind issue and comment attachments.
package storage

import (
	"context"
	"io"
)

type Storage interface {
	// Put publishes the file after reading r to EOF successfully.
	Put(ctx context.Context, key string, r io.Reader) (size int64, err error)
	Open(ctx context.Context, key string) (io.ReadSeekCloser, error)
	// Delete removes any live file and interrupted write for key.
	Delete(ctx context.Context, key string) error
}

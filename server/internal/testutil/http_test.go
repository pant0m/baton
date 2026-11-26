package testutil_test

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"baton/server/internal/testutil"
)

func TestLogBufferConcurrentWritesAndReads(t *testing.T) {
	var logs testutil.LogBuffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	const goroutines = 8
	const writesPerGoroutine = 100
	var writers sync.WaitGroup
	writers.Add(goroutines)
	for i := range goroutines {
		go func() {
			defer writers.Done()
			for j := range writesPerGoroutine {
				logger.Info("concurrent test", "goroutine", i, "write", j)
			}
		}()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range goroutines * writesPerGoroutine {
			_ = logs.String()
		}
	}()
	writers.Wait()
	<-done
}

func TestNewServerClockUsesUTCMicrosecondsAndAdvances(t *testing.T) {
	server := testutil.NewServer(t)
	now := server.Clock.Now()
	if now.Location() != time.UTC {
		t.Fatalf("clock location = %v, want UTC", now.Location())
	}
	if remainder := now.Nanosecond() % int(time.Microsecond); remainder != 0 {
		t.Fatalf("clock has %d sub-microsecond nanoseconds", remainder)
	}

	advance := 90*time.Minute + 123456*time.Microsecond
	server.Clock.Advance(advance)
	if got := server.Clock.Now().Sub(now); got != advance {
		t.Fatalf("clock advanced by %v, want %v", got, advance)
	}
	if got := server.Clock.Now().Format(time.RFC3339Nano); got != now.Add(advance).Format(time.RFC3339Nano) {
		t.Fatalf("clock value = %s, want %s", got, now.Add(advance).Format(time.RFC3339Nano))
	}
}

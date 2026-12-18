package outbound

import (
	"context"
	"sync"
	"time"
)

// WaitShutdown waits for active worker goroutines to exit until ctx expires,
// cancelling workerCancel in either case so lingering attempts terminate cleanly.
func WaitShutdown(ctx context.Context, wg *sync.WaitGroup, workerCancel context.CancelFunc) error {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		workerCancel()
		return nil
	case <-ctx.Done():
		workerCancel()
		<-done
		return ctx.Err()
	}
}

// SleepContext waits for d unless ctx is cancelled or stopCh is closed.
// Returns true if the full delay elapsed.
func SleepContext(ctx context.Context, d time.Duration, stopCh <-chan struct{}) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-stopCh:
		return false
	case <-timer.C:
		return true
	}
}

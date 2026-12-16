package cascade

import (
	"testing"
	"time"
)

type shutdownCloser struct {
	started chan struct{}
	release <-chan struct{}
}

func (c shutdownCloser) Close() error { close(c.started); <-c.release; return nil }

func TestCascadeShutdownClosesInParallelAndBoundsBlockedClose(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	first, second := make(chan struct{}), make(chan struct{})
	done := make(chan bool, 1)
	go func() {
		done <- closeCascadeConnections(50*time.Millisecond, shutdownCloser{first, release}, shutdownCloser{second, release})
	}()
	for _, started := range []chan struct{}{first, second} {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("closers did not start concurrently")
		}
	}
	select {
	case closed := <-done:
		if closed {
			t.Fatal("blocked close reported complete")
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown exceeded bound")
	}
}

func TestCascadeShutdownCompletesNormally(t *testing.T) {
	release := make(chan struct{})
	close(release)
	if !closeCascadeConnections(time.Second, shutdownCloser{make(chan struct{}), release}) {
		t.Fatal("normal close timed out")
	}
}

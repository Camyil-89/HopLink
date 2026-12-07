package ws

import (
	"bytes"
	"testing"
	"time"

	"hoplink/internal/hoplink/wire"
)

func BenchmarkPackFramesBusy(b *testing.B) {
	const frames = 24
	payload := make([]byte, 1200)
	scratch := make([]byte, 0, coalesceLimit)
	done := make(chan struct{})
	b.ReportAllocs()
	b.SetBytes(frames * int64(len(payload)))
	for i := 0; i < b.N; i++ {
		ch := make(chan []byte, frames)
		for j := 0; j < frames; j++ {
			frame, err := wire.EncodeBytes("127.0.0.1:1234", payload)
			if err != nil {
				b.Fatal(err)
			}
			ch <- frame
		}
		close(ch)
		for first := range ch {
			batch, pending := packFrames(ch, first, scratch, done)
			if pending != nil || len(batch) == 0 {
				b.Fatal("invalid batch")
			}
		}
	}
}

func TestPackFramesBoundaryAndOrder(t *testing.T) {
	ch := make(chan []byte, 2)
	first, _ := wire.EncodeBytes("first", bytes.Repeat([]byte{1}, 1200))
	second, _ := wire.EncodeBytes("second", bytes.Repeat([]byte{2}, coalesceLimit))
	ch <- second
	close(ch)
	batch, pending := packFrames(ch, first, make([]byte, 0, coalesceLimit), make(chan struct{}))
	if pending == nil {
		t.Fatal("oversized next frame must be carried over")
	}
	defer wire.ReleaseFrame(pending)
	src, payload, err := wire.DecodeBytes(batch)
	if err != nil || src != "first" || !bytes.Equal(payload, bytes.Repeat([]byte{1}, 1200)) {
		t.Fatalf("batch corrupted: %s %v", src, err)
	}
	src, payload, err = wire.DecodeBytes(pending)
	if err != nil || src != "second" || len(payload) != coalesceLimit {
		t.Fatalf("pending corrupted: %s %v", src, err)
	}
}

func TestPackFramesFlushesWithoutMoreTraffic(t *testing.T) {
	ch := make(chan []byte)
	done := make(chan struct{})
	defer close(done)
	first, _ := wire.EncodeBytes("first", []byte("payload"))
	result := make(chan []byte, 1)
	go func() {
		batch, _ := packFrames(ch, first, make([]byte, 0, coalesceLimit), done)
		result <- batch
	}()
	select {
	case batch := <-result:
		src, payload, err := wire.DecodeBytes(batch)
		if err != nil || src != "first" || string(payload) != "payload" {
			t.Fatalf("flush corrupted: %s %v", src, err)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("a lone frame was not flushed")
	}
}

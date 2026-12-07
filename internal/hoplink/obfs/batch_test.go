package obfs

import (
	"bytes"
	"net"
	"testing"

	"golang.org/x/net/ipv4"
)

// Reproduce ReadBatch's reusable message buffers on every platform, including
// Windows where the kernel batch syscall is unavailable.
type batchFixture struct {
	wire  []byte
	peer  net.UDPAddr
	reads int
}

func (f *batchFixture) ReadBatch(ms []ipv4.Message, _ int) (int, error) {
	f.reads++
	f.peer.Port = 10000 + f.reads
	for i := range ms {
		ms[i].N = copy(ms[i].Buffers[0], f.wire)
		ms[i].Addr = &f.peer
	}
	return len(ms), nil
}

func newBatchFixture(t testing.TB) (*PacketConn, *batchFixture, []byte) {
	t.Helper()
	pc, err := NewPacketConn(&net.UDPConn{}, "salamander", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	c := pc.(*PacketConn)
	payload := benchSalamanderPacket(1200)
	wire, err := c.maskWrite(payload)
	if err != nil {
		t.Fatal(err)
	}
	f := &batchFixture{wire: append([]byte(nil), wire...), peer: net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}}
	c.batchOnce.Do(func() {})
	c.batch = f
	c.batchMsgs = make([]ipv4.Message, 32)
	for i := range c.batchMsgs {
		c.batchMsgs[i].Buffers = [][]byte{make([]byte, 2048)}
	}
	return c, f, payload
}

func BenchmarkSalamanderBatchRead(b *testing.B) {
	c, _, _ := newBatchFixture(b)
	out := make([]byte, 2048)
	b.SetBytes(32 * 1200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 32; j++ {
			if n, _, err := c.ReadFrom(out); err != nil || n != 1200 {
				b.Fatalf("read %d: %v", n, err)
			}
		}
	}
}

func TestBatchReadOwnershipAcrossRefills(t *testing.T) {
	c, f, payload := newBatchFixture(t)
	out := make([]byte, 2048)
	var first net.Addr
	for i := 0; i < 96; i++ {
		n, addr, err := c.ReadFrom(out)
		if err != nil || !bytes.Equal(out[:n], payload) {
			t.Fatalf("packet %d corrupted: %v", i, err)
		}
		if i == 0 {
			first = addr
		}
		if first.String() != "127.0.0.1:10001" {
			t.Fatal("next batch mutated an address returned earlier")
		}
		if got, want := addr.(*net.UDPAddr).Port, 10001+i/32; got != want {
			t.Fatalf("packet %d peer port %d, want %d", i, got, want)
		}
		clear(out) // writes by the caller must not corrupt queued packets
	}
	if f.reads != 3 {
		t.Fatalf("read %d batches, want 3", f.reads)
	}
}

func TestBatchReadTruncatesOnlyCurrentDatagram(t *testing.T) {
	c, _, payload := newBatchFixture(t)
	small := make([]byte, 17)
	n, _, err := c.ReadFrom(small)
	if err != nil || n != len(small) || !bytes.Equal(small, payload[:len(small)]) {
		t.Fatalf("truncated packet n=%d err=%v", n, err)
	}
	out := make([]byte, 2048)
	n, _, err = c.ReadFrom(out)
	if err != nil || !bytes.Equal(out[:n], payload) {
		t.Fatalf("following packet n=%d err=%v", n, err)
	}
}

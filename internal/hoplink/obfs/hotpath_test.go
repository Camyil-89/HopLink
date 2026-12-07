package obfs

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestReadPeerCacheKeepsEarlierAddresses(t *testing.T) {
	raw, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	wrapped, err := NewPacketConn(raw, "salamander", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	receiver := wrapped.(*PacketConn)
	_ = receiver.SetReadDeadline(time.Now().Add(5 * time.Second))
	var peers []net.Addr
	var senders []net.PacketConn
	for i := 0; i < 2; i++ {
		sender, e := net.ListenPacket("udp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer sender.Close()
		senders = append(senders, sender)
		bufp, wire, e := receiver.mask([]byte{byte(i)})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = sender.WriteTo(wire, raw.LocalAddr()); e != nil {
			t.Fatal(e)
		}
		putWire(bufp)
		var got [16]byte
		n, peer, e := receiver.ReadFrom(got[:])
		if e != nil {
			t.Fatal(e)
		}
		if n != 1 || got[0] != byte(i) {
			t.Fatal("payload changed")
		}
		peers = append(peers, peer)
	}
	for i, peer := range peers {
		if peer.String() != senders[i].LocalAddr().String() {
			t.Fatalf("cached address changed: %v", peer)
		}
	}
}

func TestMaskWriteCompatibilityAndRandomFirstSalt(t *testing.T) {
	pc, err := NewPacketConn(&net.UDPConn{}, "salamander", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	c := pc.(*PacketConn)
	for _, size := range []int{1, 1200, 8192, 17} {
		payload := bytes.Repeat([]byte{0x42}, size)
		wire, err := c.maskWrite(payload)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(wire[:SalamanderSaltSize], make([]byte, SalamanderSaltSize)) {
			t.Fatal("uninitialized salt")
		}
		decoded := make([]byte, size)
		n, ok := c.unmaskInto(wire, decoded)
		if !ok || n != size || !bytes.Equal(decoded, payload) {
			t.Fatal("wire format changed")
		}
	}
}

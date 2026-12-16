package cascade

import (
	"net"
	"testing"
	"time"

	quic "github.com/apernet/quic-go"
)

func TestWarpProxyPacketPath(t *testing.T) {
	proxy, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	remote := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 443}
	pc, err := (obfsConnFactory{warpProxy: proxy.LocalAddr().String()}).New(remote)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, ok := pc.(quic.OOBCapablePacketConn); ok {
		t.Fatal("QUIC can bypass WARP using UDP OOB methods")
	}
	deadline := time.Now().Add(3 * time.Second)
	proxy.SetDeadline(deadline)
	pc.SetDeadline(deadline)
	if _, err := pc.WriteTo([]byte("request"), remote); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 128)
	n, sender, err := proxy.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != "request" {
		t.Fatalf("request = %q", buf[:n])
	}
	if _, err := proxy.WriteTo([]byte("reply"), sender); err != nil {
		t.Fatal(err)
	}
	n, peer, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != "reply" || peer.String() != remote.String() {
		t.Fatalf("reply = %q, peer = %v", buf[:n], peer)
	}
}

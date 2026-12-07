package cascade

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestOpaqueHopPreservesMaskedWireBytes(t *testing.T) {
	for _, mode := range []string{"salamander", "gecko"} {
		t.Run(mode, func(t *testing.T) {
			target, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			r, err := newOpaqueHop("127.0.0.1:0", target.LocalAddr().String(), mode)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- r.Serve(ctx) }()
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			}()
			client, err := net.Dial("udp", r.LocalAddr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(5 * time.Second))
			_ = target.SetDeadline(time.Now().Add(5 * time.Second))
			// These deliberately opaque bytes meet relay admission sizes but
			// cannot pass a real HY2 handshake or obfuscation decoder.
			packet := bytes.Repeat([]byte{0x9a}, 1400)
			if _, err = client.Write(packet); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, 2048)
			n, peer, err := target.ReadFromUDP(buf)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf[:n], packet) {
				t.Fatal("forward packet changed")
			}
			reply := []byte("opaque masked reply")
			if _, err = target.WriteToUDP(reply, peer); err != nil {
				t.Fatal(err)
			}
			n, err = client.Read(buf)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf[:n], reply) {
				t.Fatal("reverse packet changed")
			}
		})
	}
}

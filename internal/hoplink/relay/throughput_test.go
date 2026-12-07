package relay

import (
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"

	hyclient "github.com/apernet/hysteria/core/v2/client"
	hyserver "github.com/apernet/hysteria/core/v2/server"
	"hoplink/internal/hoplink/hysteria"
)

// Measure delivered application bytes, including retransmissions over two
// opaque relays. A packet echo benchmark cannot reveal QUIC's loss penalty.
func BenchmarkRelayBulk(b *testing.B) {
	for _, direction := range []string{"upload", "download"} {
		b.Run(direction, func(b *testing.B) {
			certPEM, keyPEM, err := hysteria.GenerateCertificate("localhost")
			if err != nil {
				b.Fatal(err)
			}
			cert, err := tls.X509KeyPair(certPEM, keyPEM)
			if err != nil {
				b.Fatal(err)
			}
			pc, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				b.Fatal(err)
			}
			hysteria.GrowUDPBuffers(pc)
			srv, err := hyserver.NewServer(hysteria.ExitServerConfig(pc, []tls.Certificate{cert}, "test", nil))
			if err != nil {
				b.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- srv.Serve() }()
			b.Cleanup(func() { _ = srv.Close(); <-done })
			middle := benchRelay(b, pc.LocalAddr().String(), 30*time.Second)
			entry := benchRelay(b, middle.LocalAddr().String(), 30*time.Second)
			client, _, err := hyclient.NewClient(&hyclient.Config{
				ServerAddr: entry.LocalAddr(), Auth: "test",
				TLSConfig:        hyclient.TLSConfig{ServerName: "localhost", InsecureSkipVerify: true},
				CongestionConfig: hyclient.CongestionConfig{Type: "bbr", BBRProfile: "standard"},
				QUICConfig:       hyclient.QUICConfig{InitialStreamReceiveWindow: 16 << 20, MaxStreamReceiveWindow: 16 << 20, InitialConnectionReceiveWindow: 32 << 20, MaxConnectionReceiveWindow: 32 << 20},
			})
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = client.Close() })
			sink, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = sink.Close() })
			payload := make([]byte, 8<<20)
			go func() {
				conn, err := sink.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				for {
					var command [1]byte
					if _, err = io.ReadFull(conn, command[:]); err != nil {
						return
					}
					if command[0] == 'D' {
						_, err = conn.Write(payload)
					} else {
						_, err = io.CopyN(io.Discard, conn, int64(len(payload)))
						if err == nil {
							_, err = conn.Write([]byte{1})
						}
					}
					if err != nil {
						return
					}
				}
			}()
			stream, err := client.TCP(sink.Addr().String())
			if err != nil {
				b.Fatal(err)
			}
			defer stream.Close()
			_ = stream.SetDeadline(time.Now().Add(2 * time.Minute))
			transfer := func() {
				command := byte('U')
				if direction == "download" {
					command = 'D'
				}
				if _, err = stream.Write([]byte{command}); err != nil {
					b.Fatal(err)
				}
				if command == 'D' {
					_, err = io.CopyN(io.Discard, stream, int64(len(payload)))
				} else {
					_, err = stream.Write(payload)
					if err == nil {
						var ack [1]byte
						_, err = io.ReadFull(stream, ack[:])
					}
				}
				if err != nil {
					b.Fatal(err)
				}
			}
			transfer()
			drops := entry.QueueDrops() + middle.QueueDrops()
			b.SetBytes(int64(len(payload)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				transfer()
			}
			b.StopTimer()
			b.ReportMetric(float64(b.N*len(payload))*8/b.Elapsed().Seconds()/1e6, "Mbit/s")
			b.ReportMetric(float64(entry.QueueDrops()+middle.QueueDrops()-drops)/float64(b.N), "drops/op")
		})
	}
}

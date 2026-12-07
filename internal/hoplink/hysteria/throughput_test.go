package hysteria

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	hyclient "github.com/apernet/hysteria/core/v2/client"
	hyserver "github.com/apernet/hysteria/core/v2/server"
)

// Delay packets independently of the reader, preserving ordering and bandwidth.
// Sleeping in WriteTo would instead impose an artificial packets/second limit.
type delayedPacket struct {
	b   []byte
	a   net.Addr
	due time.Time
	err error
}

type delayedConn struct {
	net.PacketConn
	packets chan delayedPacket
	stop    chan struct{}
}

func delayReads(pc net.PacketConn, delay time.Duration) *delayedConn {
	c := &delayedConn{PacketConn: pc, packets: make(chan delayedPacket, 32768), stop: make(chan struct{})}
	go func() {
		defer close(c.packets)
		buf := make([]byte, 65535)
		for {
			n, a, err := pc.ReadFrom(buf)
			p := delayedPacket{b: append([]byte(nil), buf[:n]...), a: a, due: time.Now().Add(delay), err: err}
			select {
			case c.packets <- p:
			case <-c.stop:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return c
}

func (c *delayedConn) ReadFrom(buf []byte) (int, net.Addr, error) {
	p, ok := <-c.packets
	if !ok {
		return 0, nil, net.ErrClosed
	}
	time.Sleep(time.Until(p.due))
	return copy(buf, p.b), p.a, p.err
}

// Close is called once by the server during fixture cleanup.
func (c *delayedConn) Close() error {
	select {
	case <-c.stop:
	default:
		close(c.stop)
	}
	return c.PacketConn.Close()
}

func BenchmarkWANThroughputBefore(b *testing.B)     { benchmarkWANThroughput(b, "fixed2") }
func BenchmarkWANThroughputAfter(b *testing.B)      { benchmarkWANThroughput(b, "current") }
func BenchmarkWANThroughputCapacity(b *testing.B)   { benchmarkWANThroughput(b, "capacity") }
func BenchmarkWANThroughputProduction(b *testing.B) { benchmarkWANThroughput(b, "production") }

func benchmarkWANThroughput(b *testing.B, profile string) {
	for _, rtt := range []time.Duration{80 * time.Millisecond, 160 * time.Millisecond, 260 * time.Millisecond} {
		for _, direction := range []string{"upload", "download"} {
			b.Run(fmt.Sprintf("RTT=%s/%s", rtt, direction), func(b *testing.B) {
				certPEM, keyPEM, err := GenerateCertificate("localhost")
				if err != nil {
					b.Fatal(err)
				}
				cert, err := tls.X509KeyPair(certPEM, keyPEM)
				if err != nil {
					b.Fatal(err)
				}
				raw, err := net.ListenPacket("udp", "127.0.0.1:0")
				if err != nil {
					b.Fatal(err)
				}
				GrowUDPBuffers(raw)
				cfg := ExitServerConfig(delayReads(raw, rtt), []tls.Certificate{cert}, "test", nil)
				if profile == "current" {
					cfg.QUICConfig.InitialStreamReceiveWindow = 2 << 20
					cfg.QUICConfig.MaxStreamReceiveWindow = 16 << 20
					cfg.QUICConfig.InitialConnectionReceiveWindow = 2 << 20
					cfg.QUICConfig.MaxConnectionReceiveWindow = 32 << 20
				}
				if profile == "fixed2" {
					cfg.QUICConfig.MaxStreamReceiveWindow = 2 << 20
					cfg.QUICConfig.MaxConnectionReceiveWindow = 2 << 20
				}
				if profile == "capacity" {
					cfg.QUICConfig.InitialStreamReceiveWindow = 16 << 20
					cfg.QUICConfig.MaxStreamReceiveWindow = 64 << 20
					cfg.QUICConfig.InitialConnectionReceiveWindow = 32 << 20
					cfg.QUICConfig.MaxConnectionReceiveWindow = 128 << 20
				}
				cfg.Outbound = throughputSink{}
				srv, err := hyserver.NewServer(cfg)
				if err != nil {
					b.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { done <- srv.Serve() }()
				b.Cleanup(func() { _ = srv.Close(); <-done })
				client, _, err := hyclient.NewClient(&hyclient.Config{
					ServerAddr: raw.LocalAddr(), Auth: "test",
					TLSConfig:        hyclient.TLSConfig{ServerName: "localhost", InsecureSkipVerify: true},
					CongestionConfig: hyclient.CongestionConfig{Type: "bbr", BBRProfile: "standard"},
					QUICConfig:       hyclient.QUICConfig{InitialStreamReceiveWindow: 16 << 20, MaxStreamReceiveWindow: 16 << 20, InitialConnectionReceiveWindow: 32 << 20, MaxConnectionReceiveWindow: 32 << 20},
				})
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = client.Close() })
				stream, err := client.TCP("test:80")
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
					if _, err := stream.Write([]byte{command}); err != nil {
						b.Fatal(err)
					}
					if command == 'D' {
						_, err = io.CopyN(io.Discard, stream, throughputBlock)
					} else {
						_, err = stream.Write(make([]byte, throughputBlock))
						if err == nil {
							var ack [1]byte
							_, err = io.ReadFull(stream, ack[:])
						}
					}
					if err != nil {
						b.Fatal(err)
					}
				}
				transfer() // warm up congestion control before timing
				b.SetBytes(throughputBlock)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					transfer()
				}
				b.StopTimer()
				b.ReportMetric(float64(b.N)*throughputBlock*8/b.Elapsed().Seconds()/1e6, "Mbit/s")
			})
		}
	}
}

const throughputBlock = 16 << 20

type throughputSink struct{}

func (throughputSink) TCP(string) (net.Conn, error) {
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		payload := make([]byte, throughputBlock)
		var command [1]byte
		for {
			if _, err := io.ReadFull(b, command[:]); err != nil {
				return
			}
			if command[0] == 'D' {
				if _, err := b.Write(payload); err != nil {
					return
				}
			} else {
				if _, err := io.CopyN(io.Discard, b, throughputBlock); err != nil {
					return
				}
				if _, err := b.Write([]byte{1}); err != nil {
					return
				}
			}
		}
	}()
	return a, nil
}
func (throughputSink) UDP(string) (hyserver.UDPConn, error) { return nil, net.ErrClosed }
func (throughputSink) CheckUDP(string) error                { return nil }

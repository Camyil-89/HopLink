package ws

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"hoplink/internal/hoplink/wire"

	"github.com/gorilla/websocket"
)

const (
	wsBufferSize  = 256 << 10
	wsSocketSize  = 4 << 20
	wsWriteQueue  = 1024
	coalesceLimit = 32 << 10
	coalesceWait  = time.Millisecond
)

var upgrader = websocket.Upgrader{
	CheckOrigin:       func(*http.Request) bool { return true },
	EnableCompression: false,
	ReadBufferSize:    wsBufferSize,
	WriteBufferSize:   wsBufferSize,
}

func dialer(tlsCfg *tls.Config) *websocket.Dialer {
	return &websocket.Dialer{
		TLSClientConfig:   tlsCfg,
		HandshakeTimeout:  15 * time.Second,
		EnableCompression: false,
		ReadBufferSize:    wsBufferSize,
		WriteBufferSize:   wsBufferSize,
	}
}

func packFrames(ch <-chan []byte, first []byte, scratch []byte, done <-chan struct{}) (batch []byte, pending []byte) {
	scratch = append(scratch[:0], first...)
	wire.ReleaseFrame(first)
	deadline := time.Now().Add(coalesceWait)
	var timer *time.Timer
	for len(scratch) < coalesceLimit {
		var next []byte
		var ok bool
		select {
		case <-done:
			return scratch, nil
		case next, ok = <-ch:
		default:
			// Queued frames need no timers. Start one only when waiting for
			// more traffic, and keep the original deadline for the whole batch.
			if timer == nil {
				wait := time.Until(deadline)
				if wait <= 0 {
					return scratch, nil
				}
				timer = time.NewTimer(wait)
				defer timer.Stop()
			}
			select {
			case <-done:
				return scratch, nil
			case next, ok = <-ch:
			case <-timer.C:
				return scratch, nil
			}
		}
		if !ok {
			return scratch, nil
		}
		if len(scratch)+len(next) > coalesceLimit {
			return scratch, next
		}
		scratch = append(scratch, next...)
		wire.ReleaseFrame(next)
	}
	return scratch, nil
}

func tuneConn(conn *websocket.Conn) {
	raw := conn.UnderlyingConn()
	for raw != nil {
		switch c := raw.(type) {
		case *tls.Conn:
			raw = c.NetConn()
		case *net.TCPConn:
			_ = c.SetNoDelay(true)
			_ = c.SetReadBuffer(wsSocketSize)
			_ = c.SetWriteBuffer(wsSocketSize)
			return
		default:
			return
		}
	}
}

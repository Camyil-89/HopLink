//go:build linux

package cascade

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// Unsent data beyond this waits in the application, where QUIC flow control
// can stall the client, instead of in a multi-megabyte kernel send buffer.
const tcpNotSentLowat = 128 << 10

func controlOutbound(_, _ string, c syscall.RawConn) error {
	return c.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_NODELAY, 1)
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_QUICKACK, 1)
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, tcpNotSentLowat)
	})
}

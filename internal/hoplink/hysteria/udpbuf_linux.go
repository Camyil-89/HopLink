//go:build linux

package hysteria

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
	"hoplink/internal/hoplink/log"
)

// SetRead/WriteBuffer can succeed while Linux silently clamps the request to
// net.core.[rw]mem_max. Try the socket-scoped privileged option; never change
// host-wide sysctls. A restricted VPS can refuse it, which must be observable.
func ensureUDPBuffer(pc net.PacketConn, requested int, read bool) {
	c, ok := pc.(interface {
		SyscallConn() (syscall.RawConn, error)
	})
	if !ok {
		return
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	option, force, direction := unix.SO_SNDBUF, unix.SO_SNDBUFFORCE, "send"
	if read {
		option, force, direction = unix.SO_RCVBUF, unix.SO_RCVBUFFORCE, "receive"
	}
	var actual int
	var forceErr error
	var queryErr error
	err = raw.Control(func(fd uintptr) {
		actual, queryErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, option)
		if queryErr != nil {
			return
		}
		// Linux reports twice the requested user size for bookkeeping.
		if actual >= 2*requested {
			return
		}
		forceErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, force, requested)
		actual, queryErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, option)
	})
	if err != nil || queryErr != nil {
		log.Warnf("[UDP_BUFFER_QUERY_ERROR] local=%s direction=%s control_error=%v query_error=%v", pc.LocalAddr(), direction, err, queryErr)
		return
	}
	if err == nil && actual < 2*requested {
		log.Warnf("[UDP_BUFFER_LIMIT] local=%s direction=%s requested_bytes=%d effective_user_bytes=%d force_error=%v", pc.LocalAddr(), direction, requested, actual/2, forceErr)
	}
}

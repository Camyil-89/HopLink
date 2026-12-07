//go:build !linux

package hysteria

import "net"

func ensureUDPBuffer(net.PacketConn, int, bool) {}

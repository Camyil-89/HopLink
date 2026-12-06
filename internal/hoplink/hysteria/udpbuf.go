package hysteria

import "net"

const (
	// HY2 listener. The read buffer is extra upload queue in front of QUIC
	// flow control, so it stays near one RTT of a 200 Mbit/s hop. The write
	// buffer only absorbs download bursts; BBR paces what is sent.
	udpReadBufferBytes  = 1 << 20
	udpWriteBufferBytes = 4 << 20
	// Relay listen socket: many peers, moderate kernel footprint.
	udpRelayListenBytes = 4 << 20
	// Per-relay upstream session socket: one QUIC flow, default-ish kernel buffers.
	udpRelaySessionBytes = 512 << 10
)

func GrowUDPBuffers(pc net.PacketConn) {
	setUDPReadBuffer(pc, udpReadBufferBytes)
	setUDPWriteBuffer(pc, udpWriteBufferBytes)
}

func GrowRelayListenBuffers(pc net.PacketConn) {
	setUDPBuffers(pc, udpRelayListenBytes)
}

func GrowRelaySessionBuffers(pc net.PacketConn) {
	setUDPBuffers(pc, udpRelaySessionBytes)
}

func setUDPBuffers(pc net.PacketConn, nbytes int) {
	setUDPReadBuffer(pc, nbytes)
	setUDPWriteBuffer(pc, nbytes)
}

func setUDPReadBuffer(pc net.PacketConn, nbytes int) {
	type readSetter interface{ SetReadBuffer(int) error }
	if c, ok := pc.(readSetter); ok {
		_ = c.SetReadBuffer(nbytes)
	}
}

func setUDPWriteBuffer(pc net.PacketConn, nbytes int) {
	type writeSetter interface{ SetWriteBuffer(int) error }
	if c, ok := pc.(writeSetter); ok {
		_ = c.SetWriteBuffer(nbytes)
	}
}

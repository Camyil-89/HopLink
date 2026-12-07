package hysteria

import "net"

const (
	// Absorb short bursts at high packet rates. These are socket memory
	// budgets, not bandwidth limits, and memory is occupied by queued data.
	udpReadBufferBytes   = 8 << 20
	udpWriteBufferBytes  = 8 << 20
	udpRelayListenBytes  = 8 << 20
	udpRelaySessionBytes = 4 << 20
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
		ensureUDPBuffer(pc, nbytes, true)
	}
}

func setUDPWriteBuffer(pc net.PacketConn, nbytes int) {
	type writeSetter interface{ SetWriteBuffer(int) error }
	if c, ok := pc.(writeSetter); ok {
		_ = c.SetWriteBuffer(nbytes)
		ensureUDPBuffer(pc, nbytes, false)
	}
}

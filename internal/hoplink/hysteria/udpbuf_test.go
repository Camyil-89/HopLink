package hysteria

import (
	"net"
	"testing"
)

func TestRelayBufferTiers(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	GrowUDPBuffers(pc)
	GrowRelayListenBuffers(pc)
	GrowRelaySessionBuffers(pc)
	if udpReadBufferBytes > udpWriteBufferBytes || udpRelayListenBytes <= udpRelaySessionBytes {
		t.Fatalf("buffer tiers: hy2 read=%d write=%d listen=%d session=%d", udpReadBufferBytes, udpWriteBufferBytes, udpRelayListenBytes, udpRelaySessionBytes)
	}
}

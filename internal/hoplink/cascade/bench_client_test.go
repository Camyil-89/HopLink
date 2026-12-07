package cascade

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"

	hyclient "github.com/apernet/hysteria/core/v2/client"
	"golang.org/x/crypto/blake2b"
	"hoplink/internal/hoplink/hysteria"
)

// The external client deliberately does not use HopLink's PacketConn: its
// implementation must stay identical when comparing old and new servers.
// This models a separately maintained client such as Happ, not Happ itself.
type fixedBenchFactory struct{}

func (fixedBenchFactory) New(net.Addr) (net.PacketConn, error) {
	pc, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	hysteria.GrowUDPBuffers(pc)
	password := []byte("test-mask-password")
	c := &fixedBenchMask{PacketConn: pc, readWire: make([]byte, 65535), writeWire: make([]byte, 65535+8), saltOff: 4096}
	c.readKey = append(password[:len(password):len(password)], make([]byte, 8)...)
	c.writeKey = append([]byte(nil), c.readKey...)
	return c, nil
}

type fixedBenchMask struct {
	net.PacketConn
	readMu, writeMu                        sync.Mutex
	readWire, writeWire, readKey, writeKey []byte
	salts                                  [4096]byte
	saltOff                                int
}

func (c *fixedBenchMask) ReadFrom(out []byte) (int, net.Addr, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	for {
		n, addr, err := c.PacketConn.ReadFrom(c.readWire)
		if err != nil {
			return 0, addr, err
		}
		if n <= 8 || n-8 > len(out) {
			continue
		}
		copy(c.readKey[len(c.readKey)-8:], c.readWire[:8])
		key := blake2b.Sum256(c.readKey)
		for i := 0; i < n-8; i++ {
			out[i] = c.readWire[i+8] ^ key[i%32]
		}
		return n - 8, addr, nil
	}
}
func (c *fixedBenchMask) WriteTo(p []byte, addr net.Addr) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.saltOff+8 > len(c.salts) {
		if _, err := io.ReadFull(rand.Reader, c.salts[:]); err != nil {
			return 0, err
		}
		c.saltOff = 0
	}
	wire := c.writeWire[:len(p)+8]
	copy(wire[:8], c.salts[c.saltOff:c.saltOff+8])
	c.saltOff += 8
	copy(c.writeKey[len(c.writeKey)-8:], wire[:8])
	key := blake2b.Sum256(c.writeKey)
	for i, v := range p {
		wire[i+8] = v ^ key[i%32]
	}
	_, err := c.PacketConn.WriteTo(wire, addr)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func fixedTwoNodeClient(t testing.TB, entry, pinFile string) hyclient.Client {
	return fixedTwoNodeClientWithQUIC(t, entry, pinFile, hyclient.QUICConfig{InitialStreamReceiveWindow: 16 << 20, MaxStreamReceiveWindow: 16 << 20, InitialConnectionReceiveWindow: 32 << 20, MaxConnectionReceiveWindow: 32 << 20})
}

func fixedTwoNodeClientWithQUIC(t testing.TB, entry, pinFile string, quicConfig hyclient.QUICConfig) hyclient.Client {
	t.Helper()
	addr, err := net.ResolveUDPAddr("udp", entry)
	if err != nil {
		t.Fatal(err)
	}
	pin, _, err := loadCertPin(pinFile)
	if err != nil {
		t.Fatal(err)
	}
	client, _, err := hyclient.NewClient(&hyclient.Config{
		ServerAddr: addr, Auth: "test-chain-key", ConnFactory: fixedBenchFactory{},
		TLSConfig: hyclient.TLSConfig{ServerName: "localhost", InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return fmt.Errorf("missing test certificate")
			}
			hash := sha256.Sum256(raw[0])
			if subtle.ConstantTimeCompare(pin, hash[:]) != 1 {
				return fmt.Errorf("test certificate pin mismatch")
			}
			return nil
		}},
		CongestionConfig: hyclient.CongestionConfig{Type: "bbr", BBRProfile: "standard"},
		QUICConfig:       quicConfig,
		BandwidthConfig:  hyclient.BandwidthConfig{MaxRx: 1_000_000_000},
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

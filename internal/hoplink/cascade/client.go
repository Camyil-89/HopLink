package cascade

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"strings"

	"hoplink/internal/hoplink/hysteria"
	"hoplink/internal/hoplink/obfs"

	hyclient "github.com/apernet/hysteria/core/v2/client"
)

type obfsConnFactory struct {
	mode, password string
	warpProxy      string
}

func (f obfsConnFactory) New(remote net.Addr) (net.PacketConn, error) {
	// Local ephemeral port — same as hysteria udpConnFactory (must not bind to ServerAddr).
	udpConn, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	hysteria.GrowUDPBuffers(udpConn)
	var pc net.PacketConn = udpConn
	if f.warpProxy != "" {
		proxyAddr, resolveErr := net.ResolveUDPAddr("udp", f.warpProxy)
		if resolveErr != nil {
			_ = pc.Close()
			return nil, fmt.Errorf("resolve local WARP proxy %s: %w", f.warpProxy, resolveErr)
		}
		pc = &warpProxyPacketConn{PacketConn: udpConn, proxy: proxyAddr, remote: remote}
	}
	if f.mode == "" {
		return pc, nil
	}
	return obfs.NewPacketConn(pc, f.mode, f.password)
}

// warpProxyPacketConn sends the HY2 datagrams to a loopback Xray dokodemo-door
// inbound. Xray routes that fixed UDP destination through its WARP WireGuard
// outbound. The caller continues to see the original cascade-next address.
type warpProxyPacketConn struct {
	// Expose only PacketConn: promoting UDPConn's OOB methods lets QUIC
	// bypass WriteTo/ReadFrom and send directly to the original destination.
	net.PacketConn
	proxy  *net.UDPAddr
	remote net.Addr
}

func (c *warpProxyPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	return c.PacketConn.WriteTo(p, c.proxy)
}

func (c *warpProxyPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, from, err := c.PacketConn.ReadFrom(p)
	if src, ok := from.(*net.UDPAddr); ok && err == nil && n > 0 && src.Port == c.proxy.Port && src.IP.Equal(c.proxy.IP) {
		warpReplies.Add(1)
	}
	return n, c.remote, err
}

func loadCertPin(path string) (pin []byte, serverName string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, "", fmt.Errorf("invalid PEM in %s", path)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(block.Bytes)
	return sum[:], cert.Subject.CommonName, nil
}

func newUpstreamClient(nextAddr, chainKey, sni, trustCert, obfsMode, obfsPassword, warpProxy string) (hyclient.Client, error) {
	return upstreamClient(nextAddr, chainKey, sni, trustCert, obfsMode, obfsPassword, warpProxy, true)
}

func upstreamClient(nextAddr, chainKey, sni, trustCert, obfsMode, obfsPassword, warpProxy string, lazy bool) (hyclient.Client, error) {
	nextAddr = strings.TrimSpace(nextAddr)
	if nextAddr == "" {
		return nil, nil
	}
	addr, err := net.ResolveUDPAddr("udp", nextAddr)
	if err != nil {
		return nil, fmt.Errorf("resolve cascade next %s: %w", nextAddr, err)
	}
	pin, certCN, err := loadCertPin(trustCert)
	if err != nil {
		return nil, err
	}
	tlsServerName := strings.TrimSpace(sni)
	if tlsServerName == "" {
		tlsServerName = certCN
	}
	configFunc := func() (*hyclient.Config, error) {
		return &hyclient.Config{
			ServerAddr: addr,
			Auth:       chainKey,
			ConnFactory: obfsConnFactory{
				mode:      obfsMode,
				password:  obfsPassword,
				warpProxy: warpProxy,
			},
			TLSConfig: hyclient.TLSConfig{
				ServerName:         tlsServerName,
				InsecureSkipVerify: true,
				VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
					if len(rawCerts) == 0 {
						return fmt.Errorf("upstream certificate missing")
					}
					got := sha256.Sum256(rawCerts[0])
					if subtle.ConstantTimeCompare(pin, got[:]) != 1 {
						return fmt.Errorf("upstream certificate pin mismatch")
					}
					return nil
				},
			},
			CongestionConfig: hyclient.CongestionConfig{Type: "bbr", BBRProfile: "standard"},
			QUICConfig: hyclient.QUICConfig{
				InitialStreamReceiveWindow:     16 << 20,
				MaxStreamReceiveWindow:         64 << 20,
				InitialConnectionReceiveWindow: 32 << 20,
				MaxConnectionReceiveWindow:     128 << 20,
			},
		}, nil
	}
	return hyclient.NewReconnectableClient(configFunc, nil, lazy)
}

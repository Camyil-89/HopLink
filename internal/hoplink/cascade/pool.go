package cascade

import (
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"

	hyclient "github.com/apernet/hysteria/core/v2/client"
)

// Separate QUIC connections give concurrent streams independent congestion
// and flow-control budgets and distribute packet processing across sockets.
// Each member connects lazily; a stream or UDP session always stays on the
// same member, preserving ordering and the existing masking and TLS pinning.
const upstreamPoolSize = 4

type upstreamPool struct {
	clients  []hyclient.Client
	next     atomic.Uint64
	once     sync.Once
	closeErr error
}

func newUpstreamPool(nextAddr, chainKey, sni, trustCert, obfsMode, obfsPassword, warpProxy string) (hyclient.Client, error) {
	if strings.TrimSpace(nextAddr) == "" {
		return nil, nil
	}
	p := &upstreamPool{}
	for i := 0; i < upstreamPoolSize; i++ {
		client, err := newUpstreamClient(nextAddr, chainKey, sni, trustCert, obfsMode, obfsPassword, warpProxy)
		if err != nil {
			_ = p.Close()
			return nil, err
		}
		p.clients = append(p.clients, client)
	}
	return p, nil
}

func (p *upstreamPool) pick() hyclient.Client {
	return p.clients[(p.next.Add(1)-1)%uint64(len(p.clients))]
}
func (p *upstreamPool) TCP(addr string) (net.Conn, error) { return p.pick().TCP(addr) }
func (p *upstreamPool) UDP() (hyclient.HyUDPConn, error)  { return p.pick().UDP() }
func (p *upstreamPool) Close() error {
	p.once.Do(func() {
		for _, client := range p.clients {
			p.closeErr = errors.Join(p.closeErr, client.Close())
		}
	})
	return p.closeErr
}

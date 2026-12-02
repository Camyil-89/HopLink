package cascade

import (
	"context"
	hyserver "github.com/apernet/hysteria/core/v2/server"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const dnsCacheTTL = time.Minute
const maxDNSCacheEntries = 4096

type dnsEntry struct {
	done      chan struct{}
	addresses []netip.Addr
	err       error
	expires   time.Time
}
type dnsCache struct {
	mu      sync.Mutex
	entries map[string]*dnsEntry
	lookup  func(context.Context, string, string) ([]netip.Addr, error)
	now     func() time.Time
}

func newDNSCache() *dnsCache {
	return &dnsCache{entries: make(map[string]*dnsEntry), lookup: net.DefaultResolver.LookupNetIP, now: time.Now}
}
func (c *dnsCache) resolve(host string) ([]netip.Addr, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	c.mu.Lock()
	if entry := c.entries[host]; entry != nil {
		select {
		case <-entry.done:
			if c.now().Before(entry.expires) {
				c.mu.Unlock()
				return entry.addresses, entry.err
			}
			delete(c.entries, host)
		default:
			c.mu.Unlock()
			<-entry.done
			return entry.addresses, entry.err
		}
	}
	// Bound memory, including negative answers; never evict a running lookup.
	if len(c.entries) >= maxDNSCacheEntries {
		var oldestKey string
		var oldest time.Time
		for key, entry := range c.entries {
			select {
			case <-entry.done:
				if oldestKey == "" || entry.expires.Before(oldest) {
					oldestKey, oldest = key, entry.expires
				}
			default:
			}
		}
		if oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	entry := &dnsEntry{done: make(chan struct{})}
	if len(c.entries) < maxDNSCacheEntries {
		c.entries[host] = entry
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	addresses, err := c.lookup(ctx, "ip", host)
	cancel()
	c.mu.Lock()
	entry.addresses, entry.err, entry.expires = addresses, err, c.now().Add(dnsCacheTTL)
	close(entry.done)
	c.mu.Unlock()
	return addresses, err
}

// routeDestination runs only while opening a flow. A subnet match pins the
// selected IP; upstream routing retains the original hostname.
func (r *entryRouter) routeDestination(reqAddr string) (bool, string) {
	host, port, err := net.SplitHostPort(reqAddr)
	if err != nil {
		return r.localForAddr(hostFromReqAddr(reqAddr), ""), reqAddr
	}
	p := r.patterns.Load()
	if p.domainPatterns.Match(host) || p.sniPatterns.Match(host) {
		return true, reqAddr
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return false, reqAddr
	}
	if !p.domainPatterns.hasIPRules() && !p.sniPatterns.hasIPRules() {
		return false, reqAddr
	}
	addresses, err := r.dns.resolve(host)
	if err != nil {
		return false, reqAddr
	}
	for _, addr := range addresses {
		if p.domainPatterns.matchIP(addr) || p.sniPatterns.matchIP(addr) {
			return true, net.JoinHostPort(addr.Unmap().String(), port)
		}
	}
	return false, reqAddr
}
func (r *entryRouter) outboundRoute(reqAddr string) (bool, string) {
	if r.forceLocal || r.chain == nil {
		return true, reqAddr
	}
	if local, ok := r.pending.take(parseCurrentGoroutineID()); ok && local {
		return true, reqAddr
	}
	return r.routeDestination(reqAddr)
}

// Keep the destination fixed for the lifetime of a direct UDP session.
type pinnedUDPConn struct {
	hyserver.UDPConn
	target, original string
}

func (c *pinnedUDPConn) ReadFrom(b []byte) (int, string, error) {
	n, _, err := c.UDPConn.ReadFrom(b)
	return n, c.original, err
}
func (c *pinnedUDPConn) WriteTo(b []byte, _ string) (int, error) {
	return c.UDPConn.WriteTo(b, c.target)
}

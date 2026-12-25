package cascade

import (
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"hoplink/internal/hoplink/hysteria"
	"hoplink/internal/hoplink/log"
	"hoplink/internal/hoplink/obfs"
	"hoplink/internal/hoplink/relay"

	hyserver "github.com/apernet/hysteria/core/v2/server"
)

// Run terminates HY2 only at entry and exit. Middle nodes forward opaque,
// already obfuscated packets belonging to the entry-to-exit QUIC session.
func Run(listen, role, password, sni, certPath, keyPath, certDir, usersFile, nextAddr, domainPatternsFile, sniPatternsFile, trustCert, obfsMode, obfsKeyFile, warpProxy string, refreshHours int) error {
	switch refreshHours {
	case 1, 2, 4, 6, 8, 12, 16, 24:
	default:
		return fmt.Errorf("unsupported rules refresh interval")
	}
	role = strings.ToLower(strings.TrimSpace(role))
	switch role {
	case "entry", "hop", "exit":
	default:
		return fmt.Errorf("неподдерживаемая роль каскада %q; доступны entry, hop и exit", role)
	}
	if password == "" {
		return fmt.Errorf("укажите общий непустой -key для Hysteria2")
	}
	if role == "hop" {
		r, err := newOpaqueHop(listen, nextAddr, obfsMode)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		log.Infof("[HY2_CASCADE_RELAY_START] listen=%s next=%s obfs=%s terminate_tls=false", listen, nextAddr, obfsMode)
		return r.Serve(ctx)
	}
	certs, _, _, err := hysteria.LoadCertificatePair(certPath, keyPath, certDir, sni)
	if err != nil {
		return fmt.Errorf("TLS certificate: %w", err)
	}
	var users []hysteria.User
	if role == "entry" {
		users, err = hysteria.LoadUsersFile(usersFile)
		if err != nil {
			return fmt.Errorf("users: %w", err)
		}
		for _, user := range users {
			if len(user.Password) == len(password) && subtle.ConstantTimeCompare([]byte(user.Password), []byte(password)) == 1 {
				return fmt.Errorf("пароль клиента %q должен отличаться от ключа межсерверной цепочки", user.Name)
			}
		}
	}
	var obfsPassword string
	if obfsMode != "" {
		if obfsMode != "salamander" && obfsMode != "gecko" {
			return fmt.Errorf("неподдерживаемый тип UDP-маскировки %q", obfsMode)
		}
		if obfsKeyFile == "" {
			return fmt.Errorf("для UDP-маскировки укажите -hy2-obfs-key-file")
		}
		data, readErr := os.ReadFile(obfsKeyFile)
		if readErr != nil {
			return fmt.Errorf("прочитать пароль UDP-маскировки: %w", readErr)
		}
		obfsPassword = strings.TrimSpace(string(data))
	}
	pc, err := net.ListenPacket("udp", listen)
	if err != nil {
		return fmt.Errorf("listen Hysteria2 UDP %s: %w", listen, err)
	}
	hysteria.GrowUDPBuffers(pc)
	if obfsMode != "" {
		pc, err = obfs.NewPacketConn(pc, obfsMode, obfsPassword)
		if err != nil {
			return fmt.Errorf("Hysteria2 UDP obfuscation: %w", err)
		}
	}
	var domainPatterns, sniPatterns Matcher
	if role == "entry" {
		domainPatterns, err = loadPatternsFiles(context.Background(), []string{domainPatternsFile, sniPatternsFile}, true)
		if err != nil {
			_ = pc.Close()
			return fmt.Errorf("routing rules: %w", err)
		}
	}
	trust := trustCert
	if trust == "" {
		trust = certPath
	}
	if role != "entry" && warpProxy != "" {
		return fmt.Errorf("WARP-транспорт доступен только на входном узле каскада")
	}
	upstream, err := newUpstreamPool(nextAddr, password, sni, trust, obfsMode, obfsPassword, warpProxy)
	if err != nil {
		_ = pc.Close()
		return err
	}
	config := hysteria.ExitServerConfig(pc, certs, password, users)
	var requestHook hyserver.RequestHook
	var router *entryRouter
	switch role {
	case "entry":
		chain := newChainOutbound(upstream)
		router = newEntryRouter(nextAddr, domainPatterns, sniPatterns, chain)
		requestHook = router
		config.Outbound = &entryOutbound{router: router}
	case "exit":
		config.Outbound = newDirectOutbound()
	}
	config.RequestHook = requestHook
	srv, err := hyserver.NewServer(config)
	if err != nil {
		_ = pc.Close()
		if upstream != nil {
			_ = upstream.Close()
		}
		return fmt.Errorf("create Hysteria2 server: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if warpProxy != "" && upstream != nil {
		go monitorWarp(ctx, func() error {
			client, err := upstreamClient(nextAddr, password, sni, trust, obfsMode, obfsPassword, warpProxy, false)
			if err == nil {
				_ = client.Close()
			}
			return err
		})
	}
	if router != nil {
		go router.refreshSources(ctx, domainPatternsFile, sniPatternsFile, time.Duration(refreshHours)*time.Hour)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve() }()
	log.Infof("[HY2_CASCADE_START] role=%s listen=%s next=%s domain_rules=%d sni_rules=%d obfs=%s advertised_receive_mbps=%d", role, listen, nextAddr, domainPatterns.RuleCount(), sniPatterns.RuleCount(), obfsMode, hysteria.AdvertisedReceiveBytesPerSecond*8/1_000_000)
	select {
	case <-ctx.Done():
	case err = <-serveErr:
	}
	closers := []io.Closer{srv}
	if upstream != nil {
		closers = append(closers, upstream)
	}
	if !closeCascadeConnections(3*time.Second, closers...) {
		log.Warnf("[HY2_CASCADE_STOP_TIMEOUT] role=%s; exiting with pending connections", role)
	}
	if err != nil {
		return fmt.Errorf("Hysteria2 Serve: %w", err)
	}
	log.Infof("[HY2_CASCADE_STOP] role=%s listen=%s", role, listen)
	return nil
}

// A reconnectable upstream may hold its mutex while a handshake is pending.
// Shutdown must not wait for network timeouts on each member of the pool.
func closeCascadeConnections(timeout time.Duration, closers ...io.Closer) bool {
	done := make(chan struct{}, len(closers))
	for _, closer := range closers {
		go func() { _ = closer.Close(); done <- struct{}{} }()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for range closers {
		select {
		case <-done:
		case <-timer.C:
			return false
		}
	}
	return true
}

func newOpaqueHop(listen, nextAddr, obfsMode string) (*relay.Relay, error) {
	if strings.TrimSpace(nextAddr) == "" {
		return nil, fmt.Errorf("для промежуточного узла каскада укажите -cascade-next")
	}
	return relay.NewWithObfs(listen, nextAddr, relay.DefaultIdleTimeout, obfsMode)
}

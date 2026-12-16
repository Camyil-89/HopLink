package desktop

import (
	"fmt"
	"strings"

	"hoplink/internal/hoplink/cascade"
)

func (a *App) SaveMap(servers []Server, edges []Edge) (AppConfig, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := validateMap(servers, edges); err != nil {
		return a.config, err
	}
	a.config.MapServers = append([]Server{}, servers...)
	byID := make(map[string]int, len(a.config.Servers))
	for i, s := range a.config.Servers {
		byID[s.ID] = i
	}
	for _, s := range servers {
		if i, ok := byID[s.ID]; ok {
			a.config.Servers[i] = s
		} else {
			a.config.Servers = append(a.config.Servers, s)
		}
	}
	a.config.Edges = append([]Edge{}, edges...)
	if err := a.saveMapLocked(); err != nil {
		return a.config, err
	}
	if err := a.saveLocked(); err != nil {
		return a.config, err
	}
	return a.config, nil
}
func (a *App) SaveRouteDraft(servers []Server, edges []Edge, sni string, port int, entryDomain, chainKey, cert, certKey, logLevel, obfsType, obfsPassword, relayTransport, chainMode, cascadeDomainPatterns, cascadeSNIPatterns, cascadeRuleSources string, cascadeRefreshHours int, disableServerPing, cascadeWarpEnabled bool) (AppConfig, error) {
	if err := validateMap(servers, edges); err != nil {
		return a.GetState(), err
	}
	if port < 1 || port > 65535 {
		return a.GetState(), fmt.Errorf("порт должен быть от 1 до 65535")
	}
	entryDomain = strings.TrimSpace(entryDomain)
	if err := validateEntryDomain(entryDomain); err != nil {
		return a.GetState(), err
	}
	if (cert == "") != (certKey == "") {
		return a.GetState(), fmt.Errorf("сертификат и приватный ключ нужно задать вместе")
	}
	sni = strings.TrimSpace(sni)
	if !validLogLevel(logLevel) {
		return a.GetState(), fmt.Errorf("неверный уровень логирования")
	}
	if !validObfsType(obfsType) {
		return a.GetState(), fmt.Errorf("неверный тип UDP маскировки")
	}
	if obfsType != "" && len([]byte(obfsPassword)) < 4 {
		return a.GetState(), fmt.Errorf("пароль UDP маскировки должен содержать не менее 4 байт")
	}
	if obfsType == "" {
		obfsPassword = ""
	}
	relayTransport = strings.TrimSpace(strings.ToLower(relayTransport))
	if relayTransport == "" {
		relayTransport = "udp"
	}
	if !validRelayTransport(relayTransport) {
		return a.GetState(), fmt.Errorf("неверный транспорт между реле")
	}
	chainMode = normalizeChainMode(chainMode)
	if !validChainMode(chainMode) {
		return a.GetState(), fmt.Errorf("неверный режим цепочки")
	}
	if _, err := cascade.LoadPatternsFromText(cascadeDomainPatterns); err != nil {
		return a.GetState(), fmt.Errorf("неверный regex доменов: %w", err)
	}
	if _, err := cascade.LoadPatternsFromText(cascadeSNIPatterns); err != nil {
		return a.GetState(), fmt.Errorf("неверный regex SNI: %w", err)
	}
	if err := cascade.ValidateRuleSources(cascadeRuleSources); err != nil {
		return a.GetState(), err
	}
	if ruleRefreshHours(cascadeRefreshHours) != cascadeRefreshHours {
		return a.GetState(), fmt.Errorf("invalid rules refresh interval")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config.MapServers = append([]Server{}, servers...)
	byID := make(map[string]int, len(a.config.Servers))
	for i, server := range a.config.Servers {
		byID[server.ID] = i
	}
	for _, server := range servers {
		if i, ok := byID[server.ID]; ok {
			a.config.Servers[i] = server
		} else {
			a.config.Servers = append(a.config.Servers, server)
		}
	}
	a.config.Edges = append([]Edge{}, edges...)
	a.config.SNI, a.config.Port, a.config.EntryDomain = sni, port, entryDomain
	a.config.ChainKey, a.config.Certificate, a.config.CertificateKey = chainKey, cert, certKey
	a.config.LogLevel = logLevel
	a.config.ObfsType, a.config.ObfsPassword = obfsType, obfsPassword
	a.config.RelayTransport = relayTransport
	a.config.ChainMode = chainMode
	a.config.CascadeDomainPatterns = cascadeDomainPatterns
	a.config.CascadeSNIPatterns = cascadeSNIPatterns
	a.config.CascadeRuleSources = cascadeRuleSources
	a.config.CascadeRefreshHours = cascadeRefreshHours
	a.config.DisableServerPing = disableServerPing
	a.config.CascadeWarpEnabled = cascadeWarpEnabled
	return a.config, a.saveLocked()
}
func (a *App) clearRouteMigrationLayoutsLocked(routeID string) {
	for i := range a.config.Routes {
		if a.config.Routes[i].ID == routeID {
			a.config.Routes[i].LegacyLayout = false
			a.config.Routes[i].LegacyIDLayout = false
			return
		}
	}
}

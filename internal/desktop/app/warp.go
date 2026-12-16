package desktop

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	warpAPIBase       = "https://api.cloudflareclient.com/v0a4005"
	warpClientVersion = "a-6.30-3596"
)

type warpCredentials struct {
	DeviceID   string `json:"device_id"`
	Token      string `json:"token"`
	PrivateKey string `json:"private_key"`
}

type warpAccountConfig struct {
	ClientID  string `json:"client_id"`
	Interface struct {
		Addresses struct {
			V4 string `json:"v4"`
			V6 string `json:"v6"`
		} `json:"addresses"`
	} `json:"interface"`
	Peers []struct {
		PublicKey string `json:"public_key"`
		Endpoint  struct {
			V4    string `json:"v4"`
			Ports []int  `json:"ports"`
		} `json:"endpoint"`
	} `json:"peers"`
}

type warpResponse struct {
	ID     string            `json:"id"`
	Token  string            `json:"token"`
	Config warpAccountConfig `json:"config"`
}

func warpRequest(ctx context.Context, method, url, token string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("CF-Client-Version", warpClientVersion)
	req.Header.Set("User-Agent", "HopLink-desktop")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := releaseClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cloudflare WARP API: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return nil, fmt.Errorf("прочитать ответ Cloudflare WARP API: %w", err)
	}
	if len(data) > 1<<20 {
		return nil, fmt.Errorf("ответ Cloudflare WARP API превышает 1 МБ")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Cloudflare WARP API: HTTP %d", resp.StatusCode)
	}
	return data, nil
}

func createWarpCredentials(ctx context.Context) (warpCredentials, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return warpCredentials{}, err
	}
	pubKey := base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	body, err := json.Marshal(map[string]string{
		"key":   pubKey,
		"tos":   time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"type":  "PC",
		"model": "x-ui",
		"name":  "HopLink cascade",
	})
	if err != nil {
		return warpCredentials{}, err
	}
	data, err := warpRequest(ctx, http.MethodPost, warpAPIBase+"/reg", "", body)
	if err != nil {
		return warpCredentials{}, err
	}
	var response warpResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return warpCredentials{}, fmt.Errorf("ответ регистрации WARP: %w", err)
	}
	if response.ID == "" || response.Token == "" {
		return warpCredentials{}, fmt.Errorf("Cloudflare не вернул идентификатор или токен WARP")
	}
	return warpCredentials{
		DeviceID:   response.ID,
		Token:      response.Token,
		PrivateKey: base64.StdEncoding.EncodeToString(key.Bytes()),
	}, nil
}

func fetchWarpConfig(ctx context.Context, credentials warpCredentials) (warpAccountConfig, error) {
	if credentials.DeviceID == "" || credentials.Token == "" {
		return warpAccountConfig{}, fmt.Errorf("учётные данные WARP не заданы")
	}
	data, err := warpRequest(ctx, http.MethodGet, warpAPIBase+"/reg/"+credentials.DeviceID, credentials.Token, nil)
	if err != nil {
		return warpAccountConfig{}, err
	}
	var response warpResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return warpAccountConfig{}, fmt.Errorf("конфигурация WARP: %w", err)
	}
	config := response.Config
	if len(config.Peers) == 0 || config.Peers[0].PublicKey == "" || config.Peers[0].Endpoint.V4 == "" || config.Interface.Addresses.V4 == "" {
		return warpAccountConfig{}, fmt.Errorf("Cloudflare вернул неполную WireGuard-конфигурацию WARP")
	}
	return config, nil
}

func warpReserved(clientID string) ([]int, error) {
	clientID = strings.TrimSpace(clientID)
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(clientID, "="))
	if err != nil {
		decoded, err = base64.StdEncoding.DecodeString(clientID)
	}
	if err != nil || len(decoded) < 3 {
		return nil, fmt.Errorf("Cloudflare вернул некорректный WARP client_id")
	}
	return []int{int(decoded[0]), int(decoded[1]), int(decoded[2])}, nil
}

func (a *App) ensureWarpCredentials(ctx context.Context, cfg AppConfig) (AppConfig, error) {
	// Each application gets a fresh Cloudflare device and WireGuard key pair.
	credentials, err := createWarpCredentials(ctx)
	if err != nil {
		return cfg, fmt.Errorf("регистрация WARP: %w", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.config.ActiveRouteID != cfg.ActiveRouteID {
		return cfg, fmt.Errorf("активный маршрут изменился во время регистрации WARP")
	}
	a.config.CascadeWarpDeviceID = credentials.DeviceID
	a.config.CascadeWarpToken = credentials.Token
	a.config.CascadeWarpPrivateKey = credentials.PrivateKey
	a.config.CascadeWarpLocalPort = allocateWarpLocalPort(cfg)
	if a.config.CascadeWarpLocalPort == 0 {
		return cfg, fmt.Errorf("нет свободного локального UDP-порта для WARP")
	}
	if err := a.saveLocked(); err != nil {
		return cfg, fmt.Errorf("сохранение профиля WARP в зашифрованных настройках: %w", err)
	}
	return a.config, nil
}

// RegenerateWarpToken prepares fresh credentials for the selected route.
// Remote services are updated only by Apply.
func (a *App) RegenerateWarpToken() (AppConfig, error) {
	a.mu.Lock()
	if a.applyCancel != nil {
		a.mu.Unlock()
		return AppConfig{}, fmt.Errorf("дождитесь завершения применения настроек")
	}
	if a.vaultLocked || a.config.ActiveRouteID == "" {
		a.mu.Unlock()
		return AppConfig{}, fmt.Errorf("сначала откройте настройки и выберите маршрут")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.applyCancel = cancel
	cfg := a.config
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		a.applyCancel = nil
		a.mu.Unlock()
	}()
	return a.ensureWarpCredentials(ctx, cfg)
}

func warpLocalPort(port int) (int, error) {
	localPort := port + 1
	if localPort > 65535 {
		localPort = port - 1
	}
	if localPort < 1 {
		return 0, fmt.Errorf("для WARP не удалось выделить локальный UDP-порт")
	}
	return localPort, nil
}

func allocateWarpLocalPort(cfg AppConfig) int {
	used := map[int]bool{cfg.Port: true}
	for _, route := range cfg.Routes {
		used[route.Port] = true
		if route.ID == cfg.ActiveRouteID {
			continue
		}
		port := route.CascadeWarpLocalPort
		if port == 0 && route.CascadeWarpEnabled {
			port, _ = warpLocalPort(route.Port)
		}
		used[port] = true
	}
	if cfg.CascadeWarpLocalPort > 0 && cfg.CascadeWarpLocalPort <= 65535 && !used[cfg.CascadeWarpLocalPort] {
		return cfg.CascadeWarpLocalPort
	}
	for port := 40000; port <= 65535; port++ {
		if !used[port] {
			return port
		}
	}
	return 0
}

func configuredWarpLocalPort(cfg AppConfig) (int, error) {
	if cfg.CascadeWarpLocalPort > 0 && cfg.CascadeWarpLocalPort <= 65535 {
		return cfg.CascadeWarpLocalPort, nil
	}
	return warpLocalPort(cfg.Port)
}

func warpPeerEndpoint(endpoint string, ports []int) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	defaultPort := 2408
	for _, candidate := range ports {
		if candidate > 0 && candidate <= 65535 {
			defaultPort = candidate
			break
		}
	}
	host := endpoint
	port := 0
	if parsedHost, portText, err := net.SplitHostPort(endpoint); err == nil {
		host = parsedHost
		parsedPort, portErr := strconv.Atoi(portText)
		if host == "" || portErr != nil || parsedPort < 0 || parsedPort > 65535 {
			return "", fmt.Errorf("Cloudflare вернул некорректный WARP endpoint %q", endpoint)
		}
		port = parsedPort
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || ip.To4() == nil || strings.ContainsAny(host, " \t\r\n/\\") {
		return "", fmt.Errorf("Cloudflare не вернул IPv4 WARP endpoint: %q", endpoint)
	}
	if port == 0 {
		port = defaultPort
	}
	return net.JoinHostPort(ip.To4().String(), strconv.Itoa(port)), nil
}

func buildWarpXrayConfig(ctx context.Context, cfg AppConfig, next string) ([]byte, int, string, error) {
	credentials := warpCredentials{DeviceID: cfg.CascadeWarpDeviceID, Token: cfg.CascadeWarpToken, PrivateKey: cfg.CascadeWarpPrivateKey}
	warp, err := fetchWarpConfig(ctx, credentials)
	if err != nil {
		return nil, 0, "", err
	}
	return marshalWarpXrayConfig(cfg, next, warp)
}

func marshalWarpXrayConfig(cfg AppConfig, next string, warp warpAccountConfig) ([]byte, int, string, error) {
	if len(warp.Peers) == 0 {
		return nil, 0, "", fmt.Errorf("Cloudflare не вернул WARP peer")
	}
	peerEndpoint, err := warpPeerEndpoint(warp.Peers[0].Endpoint.V4, warp.Peers[0].Endpoint.Ports)
	if err != nil {
		return nil, 0, "", err
	}
	reserved, err := warpReserved(warp.ClientID)
	if err != nil {
		return nil, 0, "", err
	}
	nextHost, nextPortText, err := net.SplitHostPort(next)
	if err != nil {
		return nil, 0, "", fmt.Errorf("адрес следующего узла для WARP: %w", err)
	}
	nextPort, err := strconv.Atoi(nextPortText)
	if err != nil || nextPort < 1 || nextPort > 65535 {
		return nil, 0, "", fmt.Errorf("неверный порт следующего узла для WARP")
	}
	localPort, err := configuredWarpLocalPort(cfg)
	if err != nil {
		return nil, 0, "", err
	}
	addresses := []string{warp.Interface.Addresses.V4}
	profile := map[string]any{
		"log": map[string]string{"loglevel": "warning"},
		"inbounds": []any{map[string]any{
			"tag": "hoplink-warp-in", "listen": "127.0.0.1", "port": localPort,
			"protocol": "dokodemo-door",
			"settings": map[string]any{"address": nextHost, "port": nextPort, "network": "udp"},
		}},
		"outbounds": []any{map[string]any{
			"tag": "hoplink-warp", "protocol": "wireguard",
			"settings": map[string]any{
				"secretKey":   cfg.CascadeWarpPrivateKey,
				"address":     addresses,
				"noKernelTun": true,
				"reserved":    reserved,
				"peers": []any{map[string]any{
					"publicKey":  warp.Peers[0].PublicKey,
					"endpoint":   peerEndpoint,
					"allowedIPs": []string{"0.0.0.0/0"},
					"keepAlive":  25,
				}},
			},
		}},
		"routing": map[string]any{"rules": []any{map[string]any{
			"type": "field", "inboundTag": []string{"hoplink-warp-in"},
			"network": "udp", "outboundTag": "hoplink-warp",
		}}},
	}
	data, err := json.MarshalIndent(profile, "", "  ")
	return data, localPort, peerEndpoint, err
}

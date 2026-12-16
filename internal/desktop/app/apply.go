package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"
	"hoplink/internal/desktop/app/remote"
	"io"
	"net"
	"os"
	"strings"
)

func (a *App) log(s string) { runtime.EventsEmit(a.ctx, "deploy-log", s) }
func (a *App) Apply() error {
	a.mu.Lock()
	if a.applyCancel != nil {
		a.mu.Unlock()
		return fmt.Errorf("synchronization already running")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.applyCancel = cancel
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		a.applyCancel = nil
		a.mu.Unlock()
	}()
	err := a.apply(ctx)
	if ctx.Err() != nil {
		a.log("Synchronization cancelled by user.")
		return fmt.Errorf("synchronization cancelled")
	}
	return err
}

func (a *App) CancelApply() bool {
	a.mu.Lock()
	cancel := a.applyCancel
	a.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (a *App) apply(ctx context.Context) error {
	a.mu.Lock()
	servers := append([]Server(nil), a.config.MapServers...)
	edges := append([]Edge(nil), a.config.Edges...)
	users := append([]User(nil), a.config.Users...)
	cfg := a.config
	a.mu.Unlock()
	installDir, unitName := routeRemoteLayout(cfg.ActiveRouteID, cfg.Routes)
	oldLayouts := previousRouteLayouts(cfg.ActiveRouteID, cfg.Routes)
	if e := validateMap(servers, edges); e != nil {
		return e
	}
	a.log(fmt.Sprintf("Проверяю карту маршрута: серверов %d, соединений %d.", len(servers), len(edges)))
	if err := ctx.Err(); err != nil {
		return err
	}
	order, e := orderedChain(servers, edges)
	if e != nil {
		return e
	}
	// Resolve deployment targets once to IPv4 so every inter-node hop uses the
	// same address family, including when a hostname publishes both A and AAAA.
	ipv4Order := append([]Server(nil), order...)
	for i := range ipv4Order {
		ipv4, resolveErr := resolveServerIPv4(ctx, order[i].Host)
		if resolveErr != nil {
			return fmt.Errorf("сервер %s: не удалось определить IPv4-адрес: %w", order[i].Host, resolveErr)
		}
		ipv4Order[i].Host = ipv4
	}
	chainHosts := make([]string, len(order))
	for i, server := range order {
		chainHosts[i] = server.Host
	}
	a.log("Порядок цепочки: " + strings.Join(chainHosts, " → "))
	activeOnMap := make(map[string]bool, len(order))
	for _, s := range order {
		activeOnMap[s.ID] = true
	}
	for _, other := range cfg.Routes {
		if other.ID == cfg.ActiveRouteID || other.Port != cfg.Port || len(other.DeployedServers) == 0 {
			continue
		}
		for _, activeServer := range order {
			for _, otherServer := range other.DeployedServers {
				if strings.EqualFold(activeServer.Host, otherServer.Host) && activeServer.SSHPort == otherServer.SSHPort {
					return fmt.Errorf("сервер %s уже использует UDP-порт %d в маршруте «%s»; задайте другому маршруту отдельный порт", activeServer.Host, cfg.Port, other.Name)
				}
			}
		}
	}
	if len(order) == 0 {
		for _, old := range cfg.DeployedServers {
			a.log("Удаляю HopLink: на карте не осталось серверов")
			if removeErr := a.removeOneAtContext(ctx, old, cfg.Port, installDir, unitName); removeErr != nil {
				return removeErr
			}
			if removeErr := a.removePreviousLayoutsContext(ctx, old, cfg.Port, oldLayouts); removeErr != nil {
				return removeErr
			}
		}
		a.mu.Lock()
		a.config.DeployedServers = []Server{}
		a.clearUserLinksLocked()
		a.clearRouteMigrationLayoutsLocked(cfg.ActiveRouteID)
		e = a.saveLocked()
		a.mu.Unlock()
		if e != nil {
			return e
		}
		return fmt.Errorf("на карте нет серверов. Установленная цепочка удалена")
	}
	activeUsers := make([]User, 0, len(users))
	for _, user := range users {
		if user.isActive() {
			activeUsers = append(activeUsers, user)
		}
	}
	a.log(fmt.Sprintf("Активных пользователей: %d; порт маршрута: %d/UDP.", len(activeUsers), cfg.Port))
	if cfg.ChainKey == "" || cfg.Certificate == "" {
		if e = a.ensureSecrets(); e != nil {
			return e
		}
		a.mu.Lock()
		cfg = a.config
		a.mu.Unlock()
	}
	a.mu.Lock()
	if e = a.ensureRelayTransportSecretsLocked(); e != nil {
		a.mu.Unlock()
		return e
	}
	cfg = a.config
	a.mu.Unlock()
	links, e := routeUserLinks(cfg, order[0], activeUsers)
	if e != nil {
		return e
	}
	a.log("Проверяю SSH-доступ ко всем серверам…")
	clients := make([]*ssh.Client, len(order))
	archs := make([]string, len(order))
	defer func() {
		for _, c := range clients {
			if c != nil {
				_ = c.Close()
			}
		}
	}()
	for i, s := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		c, e := a.sshConnectContext(ctx, s)
		if e != nil {
			return e
		}
		a.log(fmt.Sprintf("SSH подключён: %s; определяю пользователя и архитектуру…", s.Host))
		clients[i] = c
		identity, e := runRemoteContext(ctx, c, "id -un && uname -m", nil)
		if e != nil {
			return fmt.Errorf("%s: SSH preflight: %w", s.Host, e)
		}
		identityParts := strings.Fields(identity)
		if len(identityParts) < 2 {
			return fmt.Errorf("%s: could not determine remote user and architecture", s.Host)
		}
		remoteUser, machine := identityParts[0], identityParts[1]
		switch machine {
		case "x86_64":
			archs[i] = "amd64"
		case "aarch64", "arm64":
			archs[i] = "arm64"
		default:
			return fmt.Errorf("%s: unsupported architecture %s", s.Host, machine)
		}
		if remoteUser != "root" {
			a.log(fmt.Sprintf("Проверяю права установки на %s (пользователь %s)…", s.Host, remoteUser))
			if _, sudoErr := runRemoteContext(ctx, c, "sudo -n true", nil); sudoErr != nil {
				if _, e = runServerContext(ctx, c, s, "true", nil); e != nil {
					return fmt.Errorf("%s: sudo preflight failed: %w", s.Host, e)
				}
			}
		}
		if _, e = runRemoteContext(ctx, c, "command -v systemctl >/dev/null && command -v base64 >/dev/null", nil); e != nil {
			return fmt.Errorf("%s: systemctl/base64 preflight failed: %w", s.Host, e)
		}
		a.log(fmt.Sprintf("Сервер готов: %s; пользователь %s, Linux/%s, systemctl и base64 доступны.", s.Host, remoteUser, archs[i]))
	}
	var warpProfile []byte
	xrayBinary := ""
	if isCascadeMode(cfg) && cfg.CascadeWarpEnabled {
		if len(order) < 2 {
			return fmt.Errorf("для WARP-каскада добавьте минимум два узла")
		}
		cfg, e = a.ensureWarpCredentials(ctx, cfg)
		if e != nil {
			return e
		}
		next := net.JoinHostPort(ipv4Order[1].Host, fmt.Sprint(cfg.Port))
		var warpEndpoint string
		warpProfile, _, warpEndpoint, e = buildWarpXrayConfig(ctx, cfg, next)
		if e != nil {
			return fmt.Errorf("получить параметры WARP для межсерверного канала: %w", e)
		}
		a.log("WARP WireGuard endpoint: " + warpEndpoint)
		a.log("WARP-профиль зарегистрирован; через него будет направлен только UDP-канал первого узла ко второму.")
		xrayBinary, e = a.downloadXrayBinary(ctx, archs[0])
		if e != nil {
			return fmt.Errorf("подготовить WARP WireGuard-выход Xray: %w", e)
		}
		defer os.Remove(xrayBinary)
	}
	if cfg.DisableServerPing {
		a.log("Отключаю ответ на ICMP ping на узлах маршрута (пропускаю, если уже отключено)…")
		for i, s := range order {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, e := runServerContext(ctx, clients[i], s, remote.DisablePingCommand(), nil); e != nil {
				return fmt.Errorf("%s: отключение ICMP ping: %w", s.Host, e)
			}
			a.log(fmt.Sprintf("ICMP ping на %s: готово", s.Host))
		}
	}
	bins := map[string]string{}
	for _, arch := range archs {
		if bins[arch] == "" {
			if cfg.InstallSource == "github" {
				a.log("Скачиваю последний HopLink для Linux/" + arch + " с GitHub…")
			} else {
				a.log("Собираю HopLink для Linux/" + arch + " из исходников…")
			}
			p, e := a.serverBinary(ctx, arch, cfg.InstallSource, cfg.ServerVersion)
			if e != nil {
				return e
			}
			bins[arch] = p
			a.log(fmt.Sprintf("Бинарник Linux/%s подготовлен; использую его для подходящих серверов.", arch))
		}
	}
	if cfg.InstallSource == "github" {
		defer func() {
			for _, path := range bins {
				_ = os.Remove(path)
			}
		}()
	}
	// Verify every binary before stopping any running route service.
	stages := make([]string, len(order))
	for i, s := range order {
		stage := "/tmp/hoplink-" + newID()
		stages[i] = stage
		a.log(fmt.Sprintf("Готовлю временный каталог и передаю бинарник на %s (%d/%d)…", s.Host, i+1, len(order)))
		if _, e = runServerContext(ctx, clients[i], s, "mkdir -m 700 "+remote.ShellQuote(stage), nil); e != nil {
			return e
		}
		binary, e := os.ReadFile(bins[archs[i]])
		if e != nil {
			return e
		}
		if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/HopLink"), []byte(base64.StdEncoding.EncodeToString(binary))); e != nil {
			return fmt.Errorf("загрузка бинарника на %s: %w", s.Host, e)
		}
		if i == 0 && xrayBinary != "" {
			xrayData, readErr := os.ReadFile(xrayBinary)
			if readErr != nil {
				return readErr
			}
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/xray"), []byte(base64.StdEncoding.EncodeToString(xrayData))); e != nil {
				return fmt.Errorf("загрузка Xray на %s: %w", s.Host, e)
			}
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/warp_xray.json"), []byte(base64.StdEncoding.EncodeToString(warpProfile))); e != nil {
				return fmt.Errorf("загрузка конфигурации WARP на %s: %w", s.Host, e)
			}
			if _, e = runServerContext(ctx, clients[i], s, "chmod 700 "+remote.ShellQuote(stage+"/xray")+" && "+remote.ShellQuote(stage+"/xray")+" run -test -config "+remote.ShellQuote(stage+"/warp_xray.json"), nil); e != nil {
				return fmt.Errorf("проверка конфигурации WARP на %s: %w", s.Host, e)
			}
		}
		capabilities, capabilityErr := runServerContext(ctx, clients[i], s, "chmod 700 "+remote.ShellQuote(stage+"/HopLink")+" && "+remote.ShellQuote(stage+"/HopLink")+" -capabilities", nil)
		if capabilityErr != nil {
			return fmt.Errorf("%s: не удалось проверить возможности бинарника: %v", s.Host, capabilityErr)
		}
		if isCascadeMode(cfg) {
			if !strings.Contains(capabilities, "hy2-cascade-opaque-v2") {
				return fmt.Errorf("%s: бинарник не поддерживает каскад HY2; выберите сборку из текущих исходников", s.Host)
			}
			a.log(fmt.Sprintf("Бинарник на %s проверен: поддержка каскадного HY2 подтверждена.", s.Host))
		} else {
			if !strings.Contains(capabilities, "udp-relay-v1") {
				return fmt.Errorf("%s: бинарник не поддерживает UDP-реле; выберите сборку из текущих исходников или обновлённый релиз", s.Host)
			}
			if strings.TrimSpace(cfg.RelayTransport) == "ssh" && !strings.Contains(capabilities, "ssh-udp-relay-v1") {
				return fmt.Errorf("%s: бинарник не поддерживает SSH-транспорт реле; выберите сборку из текущих исходников", s.Host)
			}
			if strings.TrimSpace(cfg.RelayTransport) == "ws" && !strings.Contains(capabilities, "ws-udp-relay-v1") {
				return fmt.Errorf("%s: бинарник не поддерживает WebSocket-транспорт реле; выберите сборку из текущих исходников", s.Host)
			}
			a.log(fmt.Sprintf("Бинарник на %s проверен: поддержка UDP-реле подтверждена.", s.Host))
		}
	}
	for _, old := range cfg.DeployedServers {
		if len(oldLayouts) == 0 {
			break
		}
		if !activeOnMap[old.ID] {
			continue
		}
		a.log("Переношу старый сервис маршрута на порядковый номер: " + old.Host)
		if cleanupErr := a.removePreviousLayoutsContext(ctx, old, cfg.Port, oldLayouts); cleanupErr != nil {
			return fmt.Errorf("миграция сервиса маршрута на %s: %w", old.Host, cleanupErr)
		}
	}
	userLines := ""
	for _, u := range activeUsers {
		userLines += u.Name + " " + u.Password + "\n"
	}
	a.log("\u041e\u0441\u0442\u0430\u043d\u0430\u0432\u043b\u0438\u0432\u0430\u044e \u0442\u0435\u043a\u0443\u0449\u0438\u0435 \u0441\u043b\u0443\u0436\u0431\u044b \u043d\u0430 \u0441\u0435\u0440\u0432\u0435\u0440\u0430\u0445...")
	// Stop all units first so no node forwards into a half-updated chain.
	for i, c := range clients {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, e = runServerContext(ctx, c, order[i], "systemctl stop "+unitName+" 2>/dev/null || true", nil)
		ignoredStopStatus := false
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var missingStatus *ssh.ExitMissingError
			var exitStatus *ssh.ExitError
			if errors.As(e, &exitStatus) {
				ignoredStopStatus = true
				a.log("Stop returned a remote exit status; continuing like deploy_chain.py check=False: " + order[i].Host)
			} else if errors.Is(e, io.EOF) || errors.As(e, &missingStatus) {
				a.log("\u041f\u043e\u0441\u043b\u0435 \u043e\u0441\u0442\u0430\u043d\u043e\u0432\u043a\u0438 HopLink SSH \u043e\u0442\u043a\u043b\u044e\u0447\u0438\u043b\u0441\u044f; \u0432\u043e\u0441\u0441\u0442\u0430\u043d\u0430\u0432\u043b\u0438\u0432\u0430\u044e \u0441\u043e\u0435\u0434\u0438\u043d\u0435\u043d\u0438\u0435: " + order[i].Host)
				_ = c.Close()
				next, reconnectErr := a.reconnectSSHContext(ctx, order[i])
				if reconnectErr != nil {
					return fmt.Errorf("\u041d\u0435 \u0443\u0434\u0430\u043b\u043e\u0441\u044c \u0432\u043e\u0441\u0441\u0442\u0430\u043d\u043e\u0432\u0438\u0442\u044c SSH \u043f\u043e\u0441\u043b\u0435 \u043e\u0441\u0442\u0430\u043d\u043e\u0432\u043a\u0438 HopLink \u043d\u0430 %s: %w", order[i].Host, reconnectErr)
				}
				clients[i] = next
			} else {
				return fmt.Errorf("stop %s: %w", order[i].Host, e)
			}
		}
		if ignoredStopStatus {
			a.log("\u041f\u0440\u043e\u0434\u043e\u043b\u0436\u0430\u044e \u043f\u043e\u0434\u0433\u043e\u0442\u043e\u0432\u043a\u0443 \u0441\u0435\u0440\u0432\u0435\u0440\u0430: " + order[i].Host)
		} else {
			a.log("\u0421\u043b\u0443\u0436\u0431\u0430 \u043e\u0441\u0442\u0430\u043d\u043e\u0432\u043b\u0435\u043d\u0430: " + order[i].Host)
		}
	}
	for i, s := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		a.log(fmt.Sprintf("Формирую конфигурацию узла %d/%d: %s…", i+1, len(order), s.Host))
		stage := stages[i]
		cascade := isCascadeMode(cfg)
		last := len(order) - 1
		transport := cfg.RelayTransport
		if transport == "" {
			transport = "udp"
		}
		if !cascade && transport == "ssh" {
			if i > 0 {
				if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/relay_ssh_host.key"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.RelayTransportHostKey)))); e != nil {
					return e
				}
				if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/relay_transport_auth"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.RelayTransportClientPub)))); e != nil {
					return e
				}
			}
			if i < len(order)-1 {
				if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/relay_transport_client.key"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.RelayTransportClientKey)))); e != nil {
					return e
				}
				if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/relay_transport_next_host.pub"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.RelayTransportHostPub)))); e != nil {
					return e
				}
			}
		}
		if !cascade && transport == "ws" {
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/hy2-server.crt"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.Certificate)))); e != nil {
				return e
			}
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/hy2-server.key"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.CertificateKey)))); e != nil {
				return e
			}
		}
		if cascade || i == last {
			if cascade && i == 0 {
				a.log(fmt.Sprintf("Подготавливаю учётные данные и TLS-сертификат на входном узле %s…", s.Host))
			} else if !cascade && i == last {
				a.log(fmt.Sprintf("Подготавливаю учётные данные и TLS-сертификат на конечном узле %s…", s.Host))
			}
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/shared.key"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.ChainKey+"\n")))); e != nil {
				return e
			}
		}
		args := routeNodeArgs(cfg, ipv4Order, i, installDir)
		q := make([]string, len(args))
		for j, x := range args {
			q[j] = remote.ShellQuote(x)
		}
		unitDependencies := ""
		if cascade && i == 0 && cfg.CascadeWarpEnabled {
			unitDependencies = " " + warpUnitName(unitName)
		}
		unit := "[Unit]\nDescription=HopLink Hysteria2 relay\nAfter=network-online.target" + unitDependencies + "\nWants=network-online.target" + unitDependencies + "\n[Service]\nType=simple\nUser=root\nWorkingDirectory=" + installDir + "\nExecStart=" + strings.Join(q, " ") + "\nRestart=on-failure\nRestartSec=3\nLimitNOFILE=65535\nUMask=0077\n[Install]\nWantedBy=multi-user.target\n"
		uploadUsers := (cascade && i == 0) || (!cascade && i == last)
		uploadCerts := cascade || i == last
		if uploadUsers {
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/users.txt"), []byte(base64.StdEncoding.EncodeToString([]byte(userLines)))); e != nil {
				return e
			}
		}
		if cascade && i == 0 {
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/cascade_domains.txt"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.CascadeDomainPatterns+"\n"+cfg.CascadeRuleSources)))); e != nil {
				return e
			}
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/cascade_sni.txt"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.CascadeSNIPatterns)))); e != nil {
				return e
			}
		}
		if uploadCerts {
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/hy2-server.crt"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.Certificate)))); e != nil {
				return e
			}
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/hy2-server.key"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.CertificateKey)))); e != nil {
				return e
			}
			if cfg.ObfsType != "" {
				if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/obfs.key"), []byte(base64.StdEncoding.EncodeToString([]byte(cfg.ObfsPassword)))); e != nil {
					return e
				}
			}
		}
		if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/"+unitName), []byte(base64.StdEncoding.EncodeToString([]byte(unit)))); e != nil {
			return e
		}
		if i == 0 && cascade && cfg.CascadeWarpEnabled {
			warpUnitData := warpSystemdUnit(installDir, installDir+"/warp_xray.json")
			if _, e = runServerContext(ctx, clients[i], s, "base64 -d > "+remote.ShellQuote(stage+"/"+warpUnitName(unitName)), []byte(base64.StdEncoding.EncodeToString([]byte(warpUnitData)))); e != nil {
				return e
			}
		}
		warpUnit := warpUnitName(unitName)
		install := "set -eu; systemctl stop " + unitName + " 2>/dev/null || true; systemctl stop " + warpUnit + " 2>/dev/null || true; install -d -m 700 " + remote.ShellQuote(installDir) + "; install -m 755 " + remote.ShellQuote(stage+"/HopLink") + " " + remote.ShellQuote(installDir+"/HopLink") + "; install -m 644 " + remote.ShellQuote(stage+"/"+unitName) + " /etc/systemd/system/" + unitName + "; "
		if cascade && cfg.CascadeWarpEnabled && i == 0 {
			install += "install -m 755 " + remote.ShellQuote(stage+"/xray") + " " + remote.ShellQuote(installDir+"/xray") + "; install -m 600 " + remote.ShellQuote(stage+"/warp_xray.json") + " " + remote.ShellQuote(installDir+"/warp_xray.json") + "; install -m 644 " + remote.ShellQuote(stage+"/"+warpUnit) + " /etc/systemd/system/" + warpUnit + "; "
		} else {
			install += "systemctl disable --now " + warpUnit + " 2>/dev/null || true; rm -f -- /etc/systemd/system/" + warpUnit + " " + remote.ShellQuote(installDir+"/xray") + " " + remote.ShellQuote(installDir+"/warp_xray.json") + "; "
		}
		if cascade {
			install += "install -m 600 " + remote.ShellQuote(stage+"/shared.key") + " " + remote.ShellQuote(installDir+"/shared.key") + "; install -m 644 " + remote.ShellQuote(stage+"/hy2-server.crt") + " " + remote.ShellQuote(installDir+"/hy2-server.crt") + "; install -m 600 " + remote.ShellQuote(stage+"/hy2-server.key") + " " + remote.ShellQuote(installDir+"/hy2-server.key") + "; "
			if i == 0 {
				install += "install -m 600 " + remote.ShellQuote(stage+"/users.txt") + " " + remote.ShellQuote(installDir+"/users.txt") + "; install -m 600 " + remote.ShellQuote(stage+"/cascade_domains.txt") + " " + remote.ShellQuote(installDir+"/cascade_domains.txt") + "; install -m 600 " + remote.ShellQuote(stage+"/cascade_sni.txt") + " " + remote.ShellQuote(installDir+"/cascade_sni.txt") + "; "
			} else {
				install += "rm -f -- " + remote.ShellQuote(installDir+"/users.txt") + " " + remote.ShellQuote(installDir+"/cascade_domains.txt") + " " + remote.ShellQuote(installDir+"/cascade_sni.txt") + "; "
			}
			if cfg.ObfsType != "" {
				install += "install -m 600 " + remote.ShellQuote(stage+"/obfs.key") + " " + remote.ShellQuote(installDir+"/obfs.key") + "; "
			} else {
				install += "rm -f -- " + remote.ShellQuote(installDir+"/obfs.key") + "; "
			}
		} else if i == last {
			install += "install -m 600 " + remote.ShellQuote(stage+"/shared.key") + " " + remote.ShellQuote(installDir+"/shared.key") + "; install -m 600 " + remote.ShellQuote(stage+"/users.txt") + " " + remote.ShellQuote(installDir+"/users.txt") + "; install -m 644 " + remote.ShellQuote(stage+"/hy2-server.crt") + " " + remote.ShellQuote(installDir+"/hy2-server.crt") + "; install -m 600 " + remote.ShellQuote(stage+"/hy2-server.key") + " " + remote.ShellQuote(installDir+"/hy2-server.key") + "; "
			if cfg.ObfsType != "" {
				install += "install -m 600 " + remote.ShellQuote(stage+"/obfs.key") + " " + remote.ShellQuote(installDir+"/obfs.key") + "; "
			} else {
				install += "rm -f -- " + remote.ShellQuote(installDir+"/obfs.key") + "; "
			}
		} else {
			removeNames := []string{"shared.key", "users.txt", "obfs.key", "relay_ssh_host.key", "relay_transport_auth", "relay_transport_client.key", "relay_transport_next_host.pub", "cascade_domains.txt", "cascade_sni.txt"}
			if transport != "ws" {
				removeNames = append(removeNames, "hy2-server.crt", "hy2-server.key")
			}
			for _, name := range removeNames {
				install += "rm -f -- " + remote.ShellQuote(installDir+"/"+name) + "; "
			}
		}
		if !cascade && transport == "ws" {
			install += "install -m 644 " + remote.ShellQuote(stage+"/hy2-server.crt") + " " + remote.ShellQuote(installDir+"/hy2-server.crt") + "; install -m 600 " + remote.ShellQuote(stage+"/hy2-server.key") + " " + remote.ShellQuote(installDir+"/hy2-server.key") + "; "
		}
		if !cascade && transport == "ssh" {
			if i > 0 {
				install += "install -m 600 " + remote.ShellQuote(stage+"/relay_ssh_host.key") + " " + remote.ShellQuote(installDir+"/relay_ssh_host.key") + "; install -m 600 " + remote.ShellQuote(stage+"/relay_transport_auth") + " " + remote.ShellQuote(installDir+"/relay_transport_auth") + "; "
			}
			if i < len(order)-1 {
				install += "install -m 600 " + remote.ShellQuote(stage+"/relay_transport_client.key") + " " + remote.ShellQuote(installDir+"/relay_transport_client.key") + "; install -m 644 " + remote.ShellQuote(stage+"/relay_transport_next_host.pub") + " " + remote.ShellQuote(installDir+"/relay_transport_next_host.pub") + "; "
			}
		}
		if !cascade && i == last && transport == "ssh" && len(order) > 1 {
			install += "install -m 600 " + remote.ShellQuote(stage+"/relay_ssh_host.key") + " " + remote.ShellQuote(installDir+"/relay_ssh_host.key") + "; install -m 600 " + remote.ShellQuote(stage+"/relay_transport_auth") + " " + remote.ShellQuote(installDir+"/relay_transport_auth") + "; "
		}
		install += "rm -rf -- " + remote.ShellQuote(stage) + "; systemctl daemon-reload; systemctl enable " + unitName
		if cascade && cfg.CascadeWarpEnabled && i == 0 {
			install += " && systemctl enable " + warpUnit
		}
		a.log(fmt.Sprintf("Устанавливаю бинарник и конфигурацию на %s; настраиваю systemd-службу %s…", s.Host, unitName))
		if _, e = runServerContext(ctx, clients[i], s, install, nil); e != nil {
			return fmt.Errorf("установка %s: %w", s.Host, e)
		}
	}
	if isCascadeMode(cfg) && cfg.CascadeWarpEnabled {
		warpUnit := warpUnitName(unitName)
		command := remote.ShellQuote(installDir+"/xray") + " run -test -config " + remote.ShellQuote(installDir+"/warp_xray.json") + " && systemctl restart " + warpUnit + " && sleep 2 && systemctl is-active --quiet " + warpUnit
		if _, e = runServerContext(ctx, clients[0], order[0], command, nil); e != nil {
			out, _ := runServerContext(ctx, clients[0], order[0], "systemctl status "+warpUnit+" --no-pager -l; journalctl -u "+warpUnit+" -n 40 --no-pager", nil)
			return fmt.Errorf("%s: WARP-транспорт не запустился: %w\n%s", order[0].Host, e, out)
		}
		a.log("Изолированный WARP-транспорт на первом узле активен.")
	}
	a.log("\u0417\u0430\u043f\u0443\u0441\u043a\u0430\u044e \u0446\u0435\u043f\u043e\u0447\u043a\u0443 \u0432 \u043e\u0431\u0440\u0430\u0442\u043d\u043e\u043c \u043f\u043e\u0440\u044f\u0434\u043a\u0435...")
	for i := len(order) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		s := order[i]
		c := clients[i]
		if _, e = runServerContext(ctx, c, s, "systemctl restart "+unitName+" && sleep 2 && systemctl is-active --quiet "+unitName, nil); e != nil {
			out, _ := runServerContext(ctx, c, s, "systemctl status "+unitName+" --no-pager -l; journalctl -u "+unitName+" -n 40 --no-pager", nil)
			return fmt.Errorf("%s: сервис не запустился: %w\n%s", s.Host, e, out)
		}
		a.log("HopLink запущен и проверка systemd прошла успешно: " + s.Host)
	}
	a.log("Проверяю состояние всех служб после запуска…")
	active := map[string]bool{}
	for _, s := range order {
		active[s.ID] = true
	}
	for _, old := range cfg.DeployedServers {
		if active[old.ID] {
			continue
		}
		a.log("Удаляю HopLink с исключённого из карты сервера " + old.Host + "…")
		if cleanupErr := a.removeOneAtContext(ctx, old, cfg.Port, installDir, unitName); cleanupErr != nil {
			return cleanupErr
		}
		a.log("HopLink удалён: " + old.Host)
	}
	a.log("Сохраняю состояние маршрута и обновляю ссылки пользователей…")
	a.mu.Lock()
	a.config.ChainKey = cfg.ChainKey
	a.config.Certificate = cfg.Certificate
	a.config.CertificateKey = cfg.CertificateKey
	a.links = links
	for i := range a.config.Users {
		a.config.Users[i].Link = links[a.config.Users[i].Name]
	}
	a.config.DeployedServers = order
	a.clearRouteMigrationLayoutsLocked(cfg.ActiveRouteID)
	e = a.saveLocked()
	a.mu.Unlock()
	if e != nil {
		return e
	}
	a.log("Синхронизация цепочки завершена.")
	return nil
}

func resolveServerIPv4(ctx context.Context, host string) (string, error) {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			return ip4.String(), nil
		}
		return "", fmt.Errorf("указан только IPv6-адрес")
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return "", err
	}
	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil {
			return ip4.String(), nil
		}
	}
	return "", fmt.Errorf("DNS не вернул A-запись")
}

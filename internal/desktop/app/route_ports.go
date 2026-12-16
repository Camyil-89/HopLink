package desktop

import (
	"fmt"
	"strings"
)

func sameRouteHost(a, b Server) bool {
	return (a.ID != "" && a.ID == b.ID) || strings.EqualFold(strings.Trim(strings.TrimSpace(a.Host), "[]"), strings.Trim(strings.TrimSpace(b.Host), "[]"))
}

// Host listeners are shared even when SSH access uses different ports.
func validateSharedRoutePorts(cfg AppConfig, order []Server) error {
	_, unit := routeRemoteLayout(cfg.ActiveRouteID, cfg.Routes)
	for _, other := range cfg.Routes {
		if other.ID == cfg.ActiveRouteID || len(other.DeployedServers) == 0 {
			continue
		}
		_, otherUnit := routeRemoteLayout(other.ID, cfg.Routes)
		for _, active := range order {
			for _, deployed := range other.DeployedServers {
				if !sameRouteHost(active, deployed) {
					continue
				}
				if unit == otherUnit {
					return fmt.Errorf("маршруты используют одну службу %s на %s; проверьте номера маршрутов", unit, active.Host)
				}
				if cfg.Port == other.Port {
					return fmt.Errorf("сервер %s уже использует UDP-порт %d в маршруте «%s»; задайте отдельный порт", active.Host, cfg.Port, other.Name)
				}
				if other.CascadeWarpEnabled && normalizeChainMode(other.ChainMode) == ChainModeCascade {
					port := other.CascadeWarpLocalPort
					if port == 0 {
						port, _ = warpLocalPort(other.Port)
					}
					if cfg.Port == port {
						return fmt.Errorf("UDP-порт %d на %s занят WARP маршрута «%s»; сначала повторно примените тот маршрут для переноса WARP на отдельный порт", cfg.Port, active.Host, other.Name)
					}
				}
			}
		}
	}
	return nil
}

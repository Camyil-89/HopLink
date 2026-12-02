package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func (a *App) statsCachePath(routeID string) string {
	if a.configPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.configPath), "stats-cache", fmt.Sprintf("%x.json", sha256.Sum256([]byte(routeID))))
}
func (a *App) readStatsCache(routeID string) []RouteHopStats {
	path := a.statsCachePath(routeID)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var rows []RouteHopStats
	if json.Unmarshal(data, &rows) != nil {
		return nil
	}
	return rows
}

// GetCachedRouteTrafficStats serves a route-scoped local snapshot immediately;
// it never starts SSH connections. The regular poll then refreshes it.
func (a *App) GetCachedRouteTrafficStats(routeID string) ([]RouteHopStats, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vaultLocked {
		return nil, fmt.Errorf("разблокируйте настройки перед чтением статистики")
	}
	var route *Route
	for i := range a.config.Routes {
		if a.config.Routes[i].ID == routeID {
			route = &a.config.Routes[i]
			break
		}
	}
	if route == nil {
		return nil, fmt.Errorf("маршрут не найден")
	}
	a.statsCacheMu.Lock()
	defer a.statsCacheMu.Unlock()
	var result []RouteHopStats
	for _, row := range a.readStatsCache(routeID) {
		for _, server := range route.DeployedServers {
			if row.ServerID == server.ID && row.ServerHost == server.Host {
				row.Cached = true
				result = append(result, row)
				break
			}
		}
	}
	return result, nil
}

func (a *App) cacheHopStats(routeID string, rows []RouteHopStats) []RouteHopStats {
	a.statsCacheMu.Lock()
	defer a.statsCacheMu.Unlock()
	previous := a.readStatsCache(routeID)
	var persisted []RouteHopStats
	for i := range rows {
		row := &rows[i]
		if !row.Missing && row.Error == "" {
			row.SampledAt = time.Now().UTC().Format(time.RFC3339)
			persisted = append(persisted, *row)
			continue
		}
		for _, old := range previous {
			if old.ServerID == row.ServerID && old.ServerHost == row.ServerHost {
				row.Stats = old.Stats
				row.SampledAt = old.SampledAt
				row.Cached = true
				persisted = append(persisted, old)
				break
			}
		}
	}
	path := a.statsCachePath(routeID)
	if path != "" && len(persisted) > 0 {
		if data, err := json.Marshal(persisted); err == nil {
			if os.MkdirAll(filepath.Dir(path), 0700) == nil {
				tmp := path + ".tmp"
				if os.WriteFile(tmp, data, 0600) == nil {
					if os.Rename(tmp, path) != nil {
						_ = os.Remove(tmp)
					}
				}
			}
		}
	}
	return rows
}

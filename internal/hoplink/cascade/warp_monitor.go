package cascade

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"sync/atomic"
	"time"

	"hoplink/internal/hoplink/log"
)

// One route per service process. Avoid restarting a responsive proxy.
var warpReplies atomic.Uint64
var warpUnitPattern = regexp.MustCompile(`^hoplink(-[0-9]+)?-warp\.service$`)

type warpHealth struct {
	failures    int
	nextRestart time.Time
}

func (h *warpHealth) failed(now time.Time, received bool) bool {
	if received {
		h.failures = 0
		return false
	}
	h.failures++
	if h.failures < 3 || now.Before(h.nextRestart) {
		return false
	}
	h.nextRestart = now.Add(5 * time.Minute)
	return true
}

func monitorWarp(ctx context.Context, probe func() error) {
	unit := os.Getenv("HOPLINK_WARP_UNIT")
	var health warpHealth
	var checked, down bool
	var previous uint64
	delay := 2 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		before := warpReplies.Load()
		delay = 30 * time.Second
		if checked && !down && before != previous {
			previous = before
			continue
		}
		err := probe()
		if ctx.Err() != nil {
			return
		}
		current := warpReplies.Load()
		received := current != previous
		previous = current
		if err == nil {
			if down {
				log.Warnf("[WARP_RECOVERED] HY2 handshake through WARP succeeded")
			} else if !checked {
				log.Infof("[WARP_READY] HY2 handshake through WARP succeeded")
			}
			checked, down = true, false
			health.failures = 0
			continue
		}
		restart := health.failed(time.Now(), received)
		if !down || restart {
			log.Warnf("[WARP_PATH_DOWN] HY2 handshake failed via WARP proxy_reply=%t err=%v", received, err)
		}
		down = true
		delay = 10 * time.Second
		if restart && warpUnitPattern.MatchString(unit) && warpReplies.Load() == previous {
			log.Warnf("[WARP_RESTART] no replies, restarting %s", unit)
			bounded, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := exec.CommandContext(bounded, "systemctl", "restart", unit).Run()
			cancel()
			if err != nil {
				log.Errorf("[WARP_RESTART_FAILED] unit=%s err=%v", unit, err)
			}
		}
	}
}

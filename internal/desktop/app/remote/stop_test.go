package remote

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestBoundedRouteStop(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if _, statErr := os.Stat("C:/Program Files/Git/bin/bash.exe"); statErr == nil {
		bash = "C:/Program Files/Git/bin/bash.exe"
		err = nil
	}
	if err != nil {
		t.Skip("bash unavailable")
	}
	for _, initial := range []string{"inactive", "active"} {
		t.Run(initial, func(t *testing.T) {
			mock := `state=` + initial + `; killed=0
sleep() { :; }
systemctl() {
 case "$1" in
 stop) return 0 ;;
 show) printf '%s\n' "$state" ;;
 kill) killed=1; state=inactive; printf '%s\n' "$*" ;;
 *) return 1 ;;
 esac
}
`
			out, err := exec.Command(bash, "-c", mock+StopRouteCommand("hoplink-2.service", "hoplink-2-warp.service")).CombinedOutput()
			if err != nil {
				t.Fatalf("stop failed: %v: %s", err, out)
			}
			if initial == "active" && !strings.Contains(string(out), "kill --kill-who=all --signal=SIGKILL hoplink-2.service hoplink-2-warp.service") {
				t.Fatalf("missing scoped fallback: %s", out)
			}
			if initial == "inactive" && len(out) != 0 {
				t.Fatalf("unnecessary force kill: %s", out)
			}
		})
	}
}

package remote

import "strings"

// StopRouteCommand also bounds shutdown of older installations whose units
// still use systemd's default stop timeout. Never target another route's units.
func StopRouteCommand(unitNames ...string) string {
	quoted := make([]string, len(unitNames))
	for i, unit := range unitNames {
		quoted[i] = ShellQuote(unit)
	}
	units := strings.Join(quoted, " ")
	return "systemctl stop --no-block " + units + " 2>/dev/null || true; " +
		"attempt=0; while [ \"$attempt\" -lt 5 ]; do pending=0; for unit in " + units + "; do " +
		"state=$(systemctl show -p ActiveState --value \"$unit\" 2>/dev/null) || state=; " +
		"case \"$state\" in inactive|failed|'') ;; *) pending=1 ;; esac; done; " +
		"[ \"$pending\" -eq 0 ] && break; sleep 1; attempt=$((attempt + 1)); done; " +
		"if [ \"$pending\" -ne 0 ]; then systemctl kill --kill-who=all --signal=SIGKILL " + units + " 2>/dev/null || true; fi; " +
		"attempt=0; while [ \"$attempt\" -lt 3 ]; do pending=0; for unit in " + units + "; do " +
		"state=$(systemctl show -p ActiveState --value \"$unit\" 2>/dev/null) || state=; " +
		"case \"$state\" in inactive|failed|'') ;; *) pending=1 ;; esac; done; " +
		"[ \"$pending\" -eq 0 ] && break; sleep 1; attempt=$((attempt + 1)); done; " +
		"[ \"$pending\" -eq 0 ]"
}

package cascade

import (
	"testing"
	"time"
)

func TestWarpRecovery(t *testing.T) {
	var h warpHealth
	now := time.Now()
	for i, reply := range []bool{false, false, true, false, false, false, false} {
		if h.failed(now, reply) != (i == 5) {
			t.Fatalf("restart decision at %d", i)
		}
	}
	if !h.failed(now.Add(5*time.Minute), false) {
		t.Fatal("cooldown did not expire")
	}
	if !warpUnitPattern.MatchString("hoplink-1-warp.service") || warpUnitPattern.MatchString("hoplink-1.service") {
		t.Fatal("unexpected unit selection")
	}
}

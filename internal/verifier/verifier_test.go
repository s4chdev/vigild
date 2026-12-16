package verifier

import (
	"testing"
	"time"

	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/watcher"
)

func testVerifier(check func() watcher.Status) *Verifier {
	return &Verifier{check: check, interval: time.Millisecond, timeout: 50 * time.Millisecond}
}

func TestVerifyHealthyImmediately(t *testing.T) {
	checks := 0
	v := testVerifier(func() watcher.Status {
		checks++
		return watcher.Status{Healthy: true}
	})
	if !v.Verify() {
		t.Fatal("Verify() = false, want true for an immediately healthy service")
	}
	if checks != 1 {
		t.Errorf("checks = %d, want 1 (no needless polling)", checks)
	}
}

func TestVerifyRecoversAfterRetries(t *testing.T) {
	checks := 0
	v := testVerifier(func() watcher.Status {
		checks++
		return watcher.Status{Healthy: checks >= 4, Reason: "still starting"}
	})
	if !v.Verify() {
		t.Fatal("Verify() = false, want true once the service comes up")
	}
	if checks != 4 {
		t.Errorf("checks = %d, want 4", checks)
	}
}

func TestVerifyTimesOutUnhealthy(t *testing.T) {
	checks := 0
	v := testVerifier(func() watcher.Status {
		checks++
		return watcher.Status{Healthy: false, Reason: "connection refused"}
	})
	start := time.Now()
	if v.Verify() {
		t.Fatal("Verify() = true, want false when health never returns")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Verify() took %s, want it bounded by the timeout", elapsed)
	}
	if checks < 2 {
		t.Errorf("checks = %d, want repeated polling until the timeout", checks)
	}
}

func TestVerifyConfigBadIsNotRecovered(t *testing.T) {
	// HTTP returns 200 on a bad nginx config (the old config keeps
	// serving), so the watcher reports unhealthy from the in-container
	// config test. That must never count as recovered.
	checks := 0
	v := testVerifier(func() watcher.Status {
		checks++
		return watcher.Status{
			Healthy: false,
			Reason:  "nginx config test failed in container vigild-demo-app: unknown directive",
		}
	})
	if v.Verify() {
		t.Fatal("Verify() = true, want false while the config test fails")
	}
	if checks < 2 {
		t.Errorf("checks = %d, want polling, not a single HTTP-ok pass", checks)
	}
}

func TestNewDefaults(t *testing.T) {
	v := New(&config.Config{HealthURL: "http://127.0.0.1:18080/"})
	if v.timeout != 30*time.Second || v.interval != 2*time.Second {
		t.Errorf("defaults = timeout %s interval %s, want 30s and 2s", v.timeout, v.interval)
	}
	if v.check == nil {
		t.Error("check is nil, want the watcher full-health check")
	}
}

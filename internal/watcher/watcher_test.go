package watcher

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/s4chdev/vigild/internal/config"
)

func testWatcher(t *testing.T, run func(string, ...string) (string, error)) *Watcher {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	cfg := &config.Config{
		HealthURL: srv.URL,
		Targets: []config.Target{
			{Name: "app", Kind: "docker", Container: "vigild-demo-app"},
			{Name: "web", Kind: "docker-nginx", Container: "vigild-demo-app"},
		},
	}
	w := New(cfg)
	w.run = run
	return w
}

// A bad config inside the demo container leaves HTTP at 200, so the
// watcher must catch it through the config test alone.
func TestCheckCatchesBadNginxConfigWhileHTTPHealthy(t *testing.T) {
	w := testWatcher(t, func(name string, args ...string) (string, error) {
		if name != "docker" || strings.Join(args, " ") != "exec vigild-demo-app nginx -t" {
			t.Fatalf("unexpected check command: %s %v", name, args)
		}
		return "nginx: [emerg] unknown directive", errors.New("exit status 1")
	})
	status := w.Check()
	if status.Healthy {
		t.Fatal("bad nginx config reported healthy")
	}
	if !strings.Contains(status.Reason, "vigild-demo-app") {
		t.Fatalf("reason does not name container: %q", status.Reason)
	}
}

func TestCheckHealthyWhenConfigValid(t *testing.T) {
	w := testWatcher(t, func(string, ...string) (string, error) {
		return "nginx: configuration file test is successful", nil
	})
	if status := w.Check(); !status.Healthy {
		t.Fatalf("valid config reported unhealthy: %q", status.Reason)
	}
}

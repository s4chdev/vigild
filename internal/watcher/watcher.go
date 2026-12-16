package watcher

import (
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/s4chdev/vigild/internal/config"
)

type Status struct {
	Healthy bool
	Reason  string
	At      time.Time
}

type Watcher struct {
	cfg    *config.Config
	client *http.Client
	// run executes a read-only check command. Injectable for tests.
	run func(name string, args ...string) (string, error)
}

func New(cfg *config.Config) *Watcher {
	return &Watcher{
		cfg:    cfg,
		client: &http.Client{Timeout: 3 * time.Second},
		run: func(name string, args ...string) (string, error) {
			out, err := exec.Command(name, args...).CombinedOutput()
			return string(out), err
		},
	}
}

// Check polls the health endpoint, then any docker-nginx config tests.
// The config test matters because a bad Nginx config does not take a
// running server down: the old config keeps serving and HTTP stays 200,
// so an HTTP-only watcher would never see the second demo failure mode.
// The test runs inside the demo container only, never host Nginx.
func (w *Watcher) Check() Status {
	resp, err := w.client.Get(w.cfg.HealthURL)
	if err != nil {
		return Status{Healthy: false, Reason: fmt.Sprintf("health check failed: %v", err), At: time.Now()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Status{Healthy: false, Reason: fmt.Sprintf("health endpoint returned %d", resp.StatusCode), At: time.Now()}
	}
	for _, t := range w.cfg.Targets {
		if t.Kind != "docker-nginx" {
			continue
		}
		out, err := w.run("docker", "exec", t.Container, "nginx", "-t")
		if err != nil {
			return Status{
				Healthy: false,
				Reason: fmt.Sprintf("nginx config test failed in container %s: %s",
					t.Container, strings.TrimSpace(out)),
				At: time.Now(),
			}
		}
	}
	return Status{Healthy: true, At: time.Now()}
}

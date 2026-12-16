package watcher

import (
	"fmt"
	"net/http"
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
}

func New(cfg *config.Config) *Watcher {
	return &Watcher{cfg: cfg, client: &http.Client{Timeout: 3 * time.Second}}
}

// Check polls the health endpoint. Service-state checks (Docker, systemd)
// land next.
func (w *Watcher) Check() Status {
	resp, err := w.client.Get(w.cfg.HealthURL)
	if err != nil {
		return Status{Healthy: false, Reason: fmt.Sprintf("health check failed: %v", err), At: time.Now()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Status{Healthy: false, Reason: fmt.Sprintf("health endpoint returned %d", resp.StatusCode), At: time.Now()}
	}
	return Status{Healthy: true, At: time.Now()}
}

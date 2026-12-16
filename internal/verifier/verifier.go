package verifier

import (
	"net/http"
	"time"

	"github.com/s4chdev/vigild/internal/config"
)

type Verifier struct {
	cfg    *config.Config
	client *http.Client
}

func New(cfg *config.Config) *Verifier {
	return &Verifier{cfg: cfg, client: &http.Client{Timeout: 3 * time.Second}}
}

// Verify polls health for up to 30 seconds after a fix.
func (v *Verifier) Verify() bool {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := v.client.Get(v.cfg.HealthURL)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return true
			}
		}
		time.Sleep(2 * time.Second)
	}
	return false
}

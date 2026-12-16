package verifier

import (
	"time"

	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/watcher"
)

type Verifier struct {
	watcher *watcher.Watcher
}

func New(cfg *config.Config) *Verifier {
	return &Verifier{watcher: watcher.New(cfg)}
}

// Verify polls full health for up to 30 seconds after a fix. Full health
// includes the docker-nginx config test, not just HTTP: after a bad-config
// break HTTP never went down, so HTTP alone would call anything recovered.
func (v *Verifier) Verify() bool {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if v.watcher.Check().Healthy {
			return true
		}
		time.Sleep(2 * time.Second)
	}
	return false
}

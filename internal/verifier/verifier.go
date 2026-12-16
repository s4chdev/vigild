package verifier

import (
	"time"

	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/watcher"
)

type Verifier struct {
	// check reports full health. Injectable for tests; in production
	// it is the watcher's Check, which includes the in-container
	// nginx config test, not HTTP alone.
	check    func() watcher.Status
	interval time.Duration
	timeout  time.Duration
}

func New(cfg *config.Config) *Verifier {
	return &Verifier{
		check:    watcher.New(cfg).Check,
		interval: 2 * time.Second,
		timeout:  30 * time.Second,
	}
}

// Verify polls full health for up to the timeout after a fix. Full
// health includes the docker-nginx config test, not just HTTP: after
// a bad-config break HTTP never went down, so HTTP alone would call
// anything recovered.
func (v *Verifier) Verify() bool {
	deadline := time.Now().Add(v.timeout)
	for {
		if v.check().Healthy {
			return true
		}
		if !time.Now().Add(v.interval).Before(deadline) {
			return false
		}
		time.Sleep(v.interval)
	}
}

package collector

import (
	"os/exec"
	"strings"
	"time"

	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/watcher"
)

type Evidence struct {
	Reason    string
	At        time.Time
	Logs      string
	Service   string
	ExitState string
}

type Collector struct{ cfg *config.Config }

func New(cfg *config.Config) *Collector { return &Collector{cfg: cfg} }

// Collect grabs logs and service state for configured targets.
// Commands are read-only.
func (c *Collector) Collect(status watcher.Status) Evidence {
	ev := Evidence{Reason: status.Reason, At: status.At}
	var logs []string
	for _, t := range c.cfg.Targets {
		switch t.Kind {
		case "docker":
			logs = append(logs, run("docker", "logs", "--tail", "100", t.Container))
			ev.ExitState = run("docker", "inspect", "-f", "{{.State.Status}} exit={{.State.ExitCode}}", t.Container)
		case "nginx", "systemd":
			logs = append(logs, run("journalctl", "-u", t.Service, "-n", "100", "--no-pager"))
			ev.Service = run("systemctl", "status", t.Service, "--no-pager")
		}
	}
	ev.Logs = strings.Join(logs, "\n")
	return ev
}

func run(name string, args ...string) string {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return string(out) + "\n(error: " + err.Error() + ")"
	}
	return string(out)
}

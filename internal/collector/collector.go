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

type Collector struct {
	cfg *config.Config
	run func(string, ...string) string
}

func New(cfg *config.Config) *Collector { return &Collector{cfg: cfg, run: run} }

// Collect grabs logs and service state for configured targets.
// Commands are read-only.
func (c *Collector) Collect(status watcher.Status) Evidence {
	ev := Evidence{Reason: status.Reason, At: status.At}
	var logs []string
	for _, t := range c.cfg.Targets {
		switch t.Kind {
		case "docker":
			logs = append(logs, c.run("docker", "logs", "--tail", "100", t.Container))
			ev.ExitState = c.run("docker", "inspect", "-f", "{{.State.Status}} exit={{.State.ExitCode}}", t.Container)
		case "docker-nginx":
			// Config test output is the evidence for a bad-config break.
			// Read-only, and inside the demo container only.
			logs = append(logs, "nginx -t in "+t.Container+":\n"+
				c.run("docker", "exec", t.Container, "nginx", "-t"))
			ev.Service = "docker-nginx container=" + t.Container +
				" config=" + t.ConfigPath + " backup=" + t.BackupPath
		case "nginx", "systemd":
			logs = append(logs, c.run("journalctl", "-u", t.Service, "-n", "100", "--no-pager"))
			ev.Service = c.run("systemctl", "status", t.Service, "--no-pager")
		}
	}
	ev.Logs = strings.Join(logs, "\n")
	return ev
}

// Probe is a follow-up read-only evidence source the brain can request
// during an investigation. Probes are hardcoded: the model picks from
// this list by id and can never invent a command.
type Probe struct {
	ID          string
	Description string
}

// Probes lists the probes available for the configured targets.
func Probes(cfg *config.Config) []Probe {
	var probes []Probe
	seen := map[string]bool{}
	add := func(p Probe) {
		if !seen[p.ID] {
			seen[p.ID] = true
			probes = append(probes, p)
		}
	}
	for _, t := range cfg.Targets {
		if t.Container == "" {
			continue
		}
		switch t.Kind {
		case "docker", "docker-nginx":
			add(Probe{ID: "docker_logs:" + t.Container, Description: "last 200 log lines from container " + t.Container})
			add(Probe{ID: "docker_state:" + t.Container, Description: "inspect state and restart count of container " + t.Container})
		}
		if t.Kind == "docker-nginx" {
			add(Probe{ID: "nginx_test:" + t.Container, Description: "run nginx -t inside container " + t.Container})
		}
	}
	add(Probe{ID: "disk_usage", Description: "df -h on the host"})
	add(Probe{ID: "memory_usage", Description: "free -m on the host"})
	add(Probe{ID: "load_average", Description: "uptime on the host"})
	return probes
}

// Probe runs one read-only probe by id. Unknown ids and containers that
// are not configured targets are refused without running anything.
func (c *Collector) Probe(id string) string {
	name, arg, hasArg := strings.Cut(id, ":")
	switch name {
	case "docker_logs":
		if !c.hasContainer(arg) {
			return "unknown probe: " + id
		}
		return c.run("docker", "logs", "--tail", "200", arg)
	case "docker_state":
		if !c.hasContainer(arg) {
			return "unknown probe: " + id
		}
		return c.run("docker", "inspect", "-f", "{{.State.Status}} exit={{.State.ExitCode}} restarts={{.RestartCount}}", arg)
	case "nginx_test":
		if !c.hasDockerNginx(arg) {
			return "unknown probe: " + id
		}
		return c.run("docker", "exec", arg, "nginx", "-t")
	}
	if hasArg {
		return "unknown probe: " + id
	}
	switch name {
	case "disk_usage":
		return c.run("df", "-h", "/")
	case "memory_usage":
		return c.run("free", "-m")
	case "load_average":
		return c.run("uptime")
	}
	return "unknown probe: " + id
}

func (c *Collector) hasContainer(container string) bool {
	for _, t := range c.cfg.Targets {
		if (t.Kind == "docker" || t.Kind == "docker-nginx") && t.Container == container {
			return true
		}
	}
	return false
}

func (c *Collector) hasDockerNginx(container string) bool {
	for _, t := range c.cfg.Targets {
		if t.Kind == "docker-nginx" && t.Container == container {
			return true
		}
	}
	return false
}

func run(name string, args ...string) string {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return string(out) + "\n(error: " + err.Error() + ")"
	}
	return string(out)
}

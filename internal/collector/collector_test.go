package collector

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/watcher"
)

func TestCollectDockerEvidence(t *testing.T) {
	const (
		container = "vigild-demo-app"
		logs      = "startup complete\nworker exited\n"
		exitState = "exited exit=137\n"
	)

	c := New(&config.Config{
		Targets: []config.Target{{Name: "app", Kind: "docker", Container: container}},
	})
	var calls [][]string
	c.run = func(name string, args ...string) string {
		calls = append(calls, append([]string{name}, args...))
		switch args[0] {
		case "logs":
			return logs
		case "inspect":
			return exitState
		default:
			t.Fatalf("unexpected command %q with args %q", name, args)
			return ""
		}
	}

	status := watcher.Status{Reason: "health endpoint unavailable", At: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	got := c.Collect(status)
	want := Evidence{
		Reason:    status.Reason,
		At:        status.At,
		Logs:      logs,
		ExitState: exitState,
	}
	if got != want {
		t.Errorf("Collect() = %+v, want %+v", got, want)
	}

	wantCalls := [][]string{
		{"docker", "logs", "--tail", "100", container},
		{"docker", "inspect", "-f", "{{.State.Status}} exit={{.State.ExitCode}}", container},
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("command calls = %q, want %q", calls, wantCalls)
	}
}

func TestProbesListedForConfiguredTargets(t *testing.T) {
	cfg := &config.Config{Targets: []config.Target{
		{Name: "app", Kind: "docker", Container: "vigild-demo-app"},
		{Name: "web", Kind: "docker-nginx", Container: "vigild-demo-app"},
		{Name: "host", Kind: "systemd", Service: "nginx"},
	}}
	ids := map[string]bool{}
	for _, p := range Probes(cfg) {
		ids[p.ID] = true
	}
	for _, want := range []string{
		"docker_logs:vigild-demo-app",
		"docker_state:vigild-demo-app",
		"nginx_test:vigild-demo-app",
		"disk_usage",
		"memory_usage",
		"load_average",
	} {
		if !ids[want] {
			t.Errorf("probe %q missing from %v", want, ids)
		}
	}
}

func TestProbeRunsReadOnlyCommandsOnly(t *testing.T) {
	const container = "vigild-demo-app"
	cfg := &config.Config{Targets: []config.Target{
		{Name: "app", Kind: "docker", Container: container},
		{Name: "web", Kind: "docker-nginx", Container: container},
	}}
	c := New(cfg)
	var commands []string
	c.run = func(name string, args ...string) string {
		commands = append(commands, strings.TrimSpace(name+" "+strings.Join(args, " ")))
		return "ok"
	}

	for _, id := range []string{
		"docker_logs:" + container,
		"docker_state:" + container,
		"nginx_test:" + container,
		"disk_usage",
		"memory_usage",
		"load_average",
	} {
		if got := c.Probe(id); got != "ok" {
			t.Errorf("Probe(%q) = %q, want ok", id, got)
		}
	}
	for _, want := range []string{
		"docker logs --tail 200 " + container,
		"docker inspect -f {{.State.Status}} exit={{.State.ExitCode}} restarts={{.RestartCount}} " + container,
		"docker exec " + container + " nginx -t",
		"df -h /",
		"free -m",
		"uptime",
	} {
		found := false
		for _, cmd := range commands {
			if cmd == want {
				found = true
			}
		}
		if !found {
			t.Errorf("probe command %q not run, ran %q", want, commands)
		}
	}
}

func TestProbeRefusesUnknownAndUnconfigured(t *testing.T) {
	cfg := &config.Config{Targets: []config.Target{
		{Name: "app", Kind: "docker", Container: "vigild-demo-app"},
	}}
	c := New(cfg)
	c.run = func(name string, args ...string) string {
		t.Fatalf("unexpected execution of %q with args %q", name, args)
		return ""
	}
	for _, id := range []string{
		"rm -rf /",                            // not a probe
		"docker_logs:other-peoples-container", // container not a target
		"nginx_test:vigild-demo-app",          // no docker-nginx target configured
		"docker_logs:",                        // missing container
	} {
		if got := c.Probe(id); !strings.HasPrefix(got, "unknown probe") {
			t.Errorf("Probe(%q) = %q, want refusal", id, got)
		}
	}
}

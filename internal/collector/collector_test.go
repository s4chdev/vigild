package collector

import (
	"reflect"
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

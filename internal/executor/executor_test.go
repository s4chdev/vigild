package executor

import (
	"testing"

	"github.com/s4chdev/vigild/internal/brain"
	"github.com/s4chdev/vigild/internal/config"
)

const demoRestart = "docker restart vigild-demo-app"

func TestAllowedRequiresExactMatch(t *testing.T) {
	e := New(&config.Config{Allowlist: []string{demoRestart, ""}})

	for _, tt := range []struct {
		name    string
		command string
		want    bool
	}{
		{name: "exact match", command: demoRestart, want: true},
		{name: "prefix trick", command: demoRestart + "-evil"},
		{name: "extra argument", command: demoRestart + " another-container"},
		{name: "leading space", command: " " + demoRestart},
		{name: "extra internal space", command: "docker  restart vigild-demo-app"},
		{name: "empty command"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := e.allowed(tt.command); got != tt.want {
				t.Errorf("allowed(%q) = %t, want %t", tt.command, got, tt.want)
			}
		})
	}
}

func TestExecuteSkipsCommands(t *testing.T) {
	for _, tt := range []struct {
		name    string
		command string
		dryRun  bool
		want    string
	}{
		{name: "prefix trick is blocked", command: demoRestart + "-evil", want: "blocked: not on allowlist"},
		{name: "dry-run skips an allowlisted command", command: demoRestart, dryRun: true, want: "dry-run"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := New(&config.Config{
				Allowlist:       []string{demoRestart},
				RequireApproval: true,
				DryRun:          tt.dryRun,
			})
			e.run = func(name string, args ...string) ([]byte, error) {
				t.Fatalf("unexpected execution of %q with args %q", name, args)
				return nil, nil
			}

			got := e.Execute(&brain.Plan{Commands: []string{tt.command}})
			want := Result{Command: tt.command, Skipped: tt.want}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("Execute() = %+v, want [%+v]", got, want)
			}
		})
	}
}

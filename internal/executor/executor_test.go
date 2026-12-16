package executor

import (
	"bufio"
	"errors"
	"strings"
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
				Allowlist: []string{demoRestart},
				DryRun:    tt.dryRun,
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

func TestExecuteAbortsRestOfPlanWhenAStepFails(t *testing.T) {
	const start = "docker start vigild-demo-app"
	const restart = "docker restart vigild-demo-app"
	for _, tt := range []struct {
		name   string
		plan   []string
		fail   string // command whose execution fails, empty for none
		answer string // stdin for approvals
		want   string // skip reason on every command after the first
	}{
		{
			name:   "failed start aborts the reload",
			plan:   []string{start, restart},
			fail:   start,
			answer: "y\ny\n",
			want:   "aborted: previous command failed: " + start,
		},
		{
			name:   "rejected start aborts the reload",
			plan:   []string{start, restart},
			answer: "n\ny\n",
			want:   "aborted: previous command not approved",
		},
		{
			name: "blocked first command aborts the rest",
			plan: []string{restart + "-evil", start},
			want: "aborted: previous command blocked (not on allowlist)",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := New(&config.Config{Allowlist: []string{start, restart}})
			e.in = bufio.NewReader(strings.NewReader(tt.answer))
			e.run = func(name string, args ...string) ([]byte, error) {
				cmd := strings.Fields(tt.fail)
				if name == cmd[0] && strings.Join(args, " ") == strings.Join(cmd[1:], " ") {
					return []byte("exit status 1"), errors.New("exit status 1")
				}
				t.Fatalf("unexpected execution of %q with args %q", name, args)
				return nil, nil
			}

			got := e.Execute(&brain.Plan{Commands: tt.plan})
			if len(got) != 2 {
				t.Fatalf("results = %d, want 2 (every command reported)", len(got))
			}
			for _, r := range got[1:] {
				if r.Skipped != tt.want {
					t.Errorf("later command %q skipped = %q, want %q", r.Command, r.Skipped, tt.want)
				}
			}
		})
	}
}

func TestExecuteDryRunDoesNotAbortThePlan(t *testing.T) {
	// Dry-run steps run nothing, so they fail nothing: the whole plan
	// must still be previewed.
	e := New(&config.Config{
		Allowlist: []string{demoRestart},
		DryRun:    true,
	})
	got := e.Execute(&brain.Plan{Commands: []string{demoRestart, demoRestart}})
	if len(got) != 2 || got[1].Skipped != "dry-run" {
		t.Fatalf("Execute() = %+v, want both commands skipped as dry-run", got)
	}
}

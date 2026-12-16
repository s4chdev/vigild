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
		{name: "prefix trick invalidates the plan", command: demoRestart + "-evil", want: "plan invalid: command not on allowlist: " + demoRestart + "-evil"},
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
			name: "blocked first command invalidates the whole plan",
			plan: []string{restart + "-evil", start},
			want: "plan invalid: command not on allowlist: " + restart + "-evil",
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

const (
	demoRestore = "docker exec vigild-demo-app cp /etc/nginx/conf.d/default.conf.vigild-backup /etc/nginx/conf.d/default.conf"
	demoTest    = "docker exec vigild-demo-app nginx -t"
	demoReload  = "docker exec vigild-demo-app nginx -s reload"
)

func validationExecutor() *Executor {
	return New(&config.Config{Allowlist: []string{
		demoRestart, demoRestore, demoTest, demoReload,
	}})
}

func TestValidatePlan(t *testing.T) {
	for _, tt := range []struct {
		name string
		plan *brain.Plan
		want string // substring of the rejection reason, empty for valid
	}{
		{name: "valid single command", plan: &brain.Plan{Commands: []string{demoRestart}}},
		{name: "valid restore test reload", plan: &brain.Plan{Commands: []string{demoRestore, demoTest, demoReload}}},
		{name: "valid test then reload", plan: &brain.Plan{Commands: []string{demoTest, demoReload}}},
		{name: "empty plan", plan: &brain.Plan{}, want: "plan has no commands"},
		{name: "nil plan", plan: nil, want: "plan has no commands"},
		{name: "blocked later command", plan: &brain.Plan{Commands: []string{demoRestart, demoRestart + "-evil"}}, want: "command not on allowlist"},
		{name: "reload without test", plan: &brain.Plan{Commands: []string{demoReload}}, want: "reload without an earlier nginx -t"},
		{name: "reload before test", plan: &brain.Plan{Commands: []string{demoReload, demoTest}}, want: "reload without an earlier nginx -t"},
		{name: "restore after test", plan: &brain.Plan{Commands: []string{demoTest, demoRestore, demoReload}}, want: "restore must come before"},
		{name: "restore after reload", plan: &brain.Plan{Commands: []string{demoTest, demoReload, demoRestore}}, want: "restore must come before"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := validationExecutor().Validate(tt.plan)
			if tt.want == "" && got != "" {
				t.Errorf("Validate() = %q, want valid", got)
			}
			if tt.want != "" && !strings.Contains(got, tt.want) {
				t.Errorf("Validate() = %q, want substring %q", got, tt.want)
			}
		})
	}
}

func TestExecuteInvalidPlanRunsNothing(t *testing.T) {
	// The valid first command must not run when a later command is
	// blocked: validation happens before any execution or approval.
	e := validationExecutor()
	e.in = bufio.NewReader(strings.NewReader("y\ny\n"))
	e.run = func(name string, args ...string) ([]byte, error) {
		t.Fatalf("invalid plan executed %q %q", name, args)
		return nil, nil
	}
	got := e.Execute(&brain.Plan{Commands: []string{demoRestart, "docker restart other-app"}})
	if len(got) != 2 {
		t.Fatalf("results = %d, want 2 (every command reported)", len(got))
	}
	for _, r := range got {
		if !strings.HasPrefix(r.Skipped, "plan invalid: ") {
			t.Errorf("command %q skipped = %q, want plan invalid reason", r.Command, r.Skipped)
		}
	}
}

func TestExecuteInvalidPlanRunsNothingInDryRun(t *testing.T) {
	e := validationExecutor()
	e.cfg.DryRun = true
	got := e.Execute(&brain.Plan{Commands: []string{demoReload}})
	if len(got) != 1 || !strings.Contains(got[0].Skipped, "plan invalid:") {
		t.Fatalf("Execute() = %+v, want the reload skipped as plan invalid, not previewed as dry-run", got)
	}
}

func TestExecuteValidRestoreTestReloadInOrder(t *testing.T) {
	e := validationExecutor()
	e.in = bufio.NewReader(strings.NewReader("y\ny\ny\n"))
	var ran []string
	e.run = func(name string, args ...string) ([]byte, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return []byte("ok"), nil
	}
	plan := []string{demoRestore, demoTest, demoReload}
	got := e.Execute(&brain.Plan{Commands: plan})
	if len(got) != 3 {
		t.Fatalf("results = %d, want 3", len(got))
	}
	for _, r := range got {
		if r.Skipped != "" || r.Err != "" {
			t.Errorf("command %q = %+v, want executed cleanly", r.Command, r)
		}
	}
	if strings.Join(ran, "|") != strings.Join(plan, "|") {
		t.Errorf("executed order = %v, want %v", ran, plan)
	}
}

package executor

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/s4chdev/vigild/internal/brain"
	"github.com/s4chdev/vigild/internal/config"
)

type Result struct {
	Command string
	Output  string
	Err     string
	Skipped string
}

type Executor struct {
	cfg *config.Config
	run func(string, ...string) ([]byte, error)
	// One shared reader: a fresh bufio.Reader per approval can buffer and
	// swallow the next answer when a plan has several commands, which the
	// nginx restore, test, reload sequence does.
	in *bufio.Reader
}

func New(cfg *config.Config) *Executor {
	return &Executor{
		cfg: cfg,
		in:  bufio.NewReader(os.Stdin),
		run: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).CombinedOutput()
		},
	}
}

// Execute runs allowlisted commands from the plan, after approval.
// Anything not on the allowlist is blocked and explained.
func (e *Executor) Execute(plan *brain.Plan) []Result {
	var results []Result
	for i, cmd := range plan.Commands {
		if !e.allowed(cmd) {
			results = append(results, Result{Command: cmd, Skipped: "blocked: not on allowlist"})
			fmt.Printf("vigild: BLOCKED (not allowlisted): %s\n", cmd)
			continue
		}
		if e.cfg.DryRun {
			results = append(results, Result{Command: cmd, Skipped: "dry-run"})
			fmt.Printf("vigild: dry-run, would run: %s\n", cmd)
			continue
		}
		if e.cfg.RequireApproval && !e.approve(cmd, riskAt(plan, i)) {
			results = append(results, Result{Command: cmd, Skipped: "not approved"})
			continue
		}
		parts := strings.Fields(cmd)
		out, err := e.run(parts[0], parts[1:]...)
		r := Result{Command: cmd, Output: string(out)}
		if err != nil {
			r.Err = err.Error()
		}
		results = append(results, r)
	}
	return results
}

// allowed requires an exact match. Prefix matching would let
// "docker restart vigild-demo-app" also authorise restarting a
// different container whose name starts the same way, which is
// exactly what the shared-VPS safety model must not allow.
func (e *Executor) allowed(cmd string) bool {
	if strings.TrimSpace(cmd) == "" {
		return false
	}
	for _, entry := range e.cfg.Allowlist {
		if cmd == entry {
			return true
		}
	}
	return false
}

func riskAt(plan *brain.Plan, i int) string {
	if i < len(plan.Risks) {
		return plan.Risks[i]
	}
	return "unspecified"
}

func (e *Executor) approve(cmd, risk string) bool {
	fmt.Printf("vigild: run `%s`? risk: %s [y/N] ", cmd, risk)
	line, _ := e.in.ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "y")
}

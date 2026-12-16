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

// Validate checks the whole plan before anything runs, including in
// dry-run. A plan that is partly valid must not partly execute: if a
// later command is blocked or the ordering is unsafe, the earlier
// commands must not have run either. Returns "" for a valid plan,
// otherwise the reason it was rejected.
func (e *Executor) Validate(plan *brain.Plan) string {
	if plan == nil || len(plan.Commands) == 0 {
		return "plan has no commands"
	}
	for _, cmd := range plan.Commands {
		if !e.allowed(cmd) {
			return "command not on allowlist: " + cmd
		}
	}
	seenTest, seenReload := false, false
	for _, cmd := range plan.Commands {
		switch {
		case isNginxReload(cmd):
			if !seenTest {
				return "nginx reload without an earlier nginx -t in the same plan: " + cmd
			}
			seenReload = true
		case isNginxTest(cmd):
			seenTest = true
		case isConfigRestore(cmd):
			if seenTest || seenReload {
				return "config restore must come before the nginx test/reload sequence: " + cmd
			}
		}
	}
	return ""
}

// isNginxTest reports whether the command tests the nginx config,
// e.g. "docker exec vigild-demo-app nginx -t".
func isNginxTest(cmd string) bool {
	fields := strings.Fields(cmd)
	for i, f := range fields {
		if f == "nginx" && i+1 < len(fields) && fields[i+1] == "-t" {
			return true
		}
	}
	return false
}

// isNginxReload reports whether the command reloads nginx,
// e.g. "docker exec vigild-demo-app nginx -s reload".
func isNginxReload(cmd string) bool {
	fields := strings.Fields(cmd)
	for i, f := range fields {
		if f != "nginx" {
			continue
		}
		for _, arg := range fields[i+1:] {
			if arg == "reload" {
				return true
			}
		}
	}
	return false
}

// isConfigRestore reports whether the command copies a config file,
// e.g. restoring the backup over the live config with cp. A restore
// after the test or reload would put an untested config live.
func isConfigRestore(cmd string) bool {
	for _, f := range strings.Fields(cmd) {
		if f == "cp" {
			return true
		}
	}
	return false
}

// Execute runs allowlisted commands from the plan, after approval.
// The whole plan is validated first (see Validate): an invalid plan
// runs nothing at all, not even its valid prefix.
//
// The plan is a sequence, not a menu. If a command fails, is rejected,
// or is blocked, every later command is aborted: it was conditioned on
// this one succeeding, and running it can make things worse. A failed
// `nginx -t` must never be followed by a reload. Only dry-run steps
// abort nothing, because nothing ran.
func (e *Executor) Execute(plan *brain.Plan) []Result {
	if reason := e.Validate(plan); reason != "" {
		fmt.Printf("vigild: PLAN INVALID (%s): no commands will run\n", reason)
		results := []Result{}
		if plan != nil {
			for _, cmd := range plan.Commands {
				results = append(results, Result{Command: cmd, Skipped: "plan invalid: " + reason})
			}
		}
		return results
	}
	var results []Result
	var aborted string
	for i, cmd := range plan.Commands {
		if aborted != "" {
			results = append(results, Result{Command: cmd, Skipped: "aborted: " + aborted})
			fmt.Printf("vigild: ABORTED (%s): %s\n", aborted, cmd)
			continue
		}
		if !e.allowed(cmd) {
			results = append(results, Result{Command: cmd, Skipped: "blocked: not on allowlist"})
			fmt.Printf("vigild: BLOCKED (not allowlisted): %s\n", cmd)
			aborted = "previous command blocked (not on allowlist)"
			continue
		}
		if e.cfg.DryRun {
			results = append(results, Result{Command: cmd, Skipped: "dry-run"})
			fmt.Printf("vigild: dry-run, would run: %s\n", cmd)
			continue
		}
		if !e.approve(cmd, riskAt(plan, i)) {
			results = append(results, Result{Command: cmd, Skipped: "not approved"})
			aborted = "previous command not approved"
			continue
		}
		parts := strings.Fields(cmd)
		out, err := e.run(parts[0], parts[1:]...)
		r := Result{Command: cmd, Output: string(out)}
		if err != nil {
			r.Err = err.Error()
			aborted = fmt.Sprintf("previous command failed: %s", cmd)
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

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s4chdev/vigild/internal/brain"
	"github.com/s4chdev/vigild/internal/collector"
	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/executor"
	"github.com/s4chdev/vigild/internal/report"
	"github.com/s4chdev/vigild/internal/watcher"
)

const demoStart = "docker start vigild-demo-app"

func downStatus() watcher.Status {
	return watcher.Status{At: time.Now(), Reason: "demo is down"}
}

func investigation(diagnosis string, commands ...string) *brain.Investigation {
	return &brain.Investigation{
		Plan:   &brain.Plan{Diagnosis: diagnosis, Commands: commands},
		Rounds: []brain.Round{{Kind: "plan", ServedModel: "test-model"}},
	}
}

func TestRunOnceHealthy(t *testing.T) {
	checks := 0
	a := agent{check: func() watcher.Status {
		checks++
		return watcher.Status{Healthy: true}
	}}

	if err := a.run(true, time.Hour, nil); err != nil {
		t.Fatal(err)
	}
	if checks != 1 {
		t.Errorf("health checks = %d, want 1", checks)
	}
}

func TestRunOncePreviewsUnhealthyPlan(t *testing.T) {
	cfg := &config.Config{DryRun: true, Allowlist: []string{demoStart}, ReportDir: t.TempDir()}
	checks, investigations := 0, 0
	a := agent{
		check: func() watcher.Status {
			checks++
			return downStatus()
		},
		collect: func(status watcher.Status) collector.Evidence {
			return collector.Evidence{At: status.At, Reason: status.Reason, ExitState: "exited exit=0"}
		},
		probe: func(string) string {
			t.Fatal("probe must not run when the plan is final")
			return ""
		},
		investigate: func(ev collector.Evidence, _ brain.ProbeRunner) (*brain.Investigation, error) {
			investigations++
			if ev.ExitState != "exited exit=0" {
				t.Fatalf("diagnosis exit state = %q", ev.ExitState)
			}
			return investigation("vigild-demo-app stopped", demoStart), nil
		},
		execute:  executor.New(cfg).Execute,
		reporter: report.New(cfg),
	}

	if err := a.run(true, time.Hour, nil); err != nil {
		t.Fatal(err)
	}
	if checks != 1 || investigations != 1 {
		t.Errorf("health checks = %d and investigations = %d, want one each", checks, investigations)
	}
	entries, err := os.ReadDir(cfg.ReportDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("reports = %d, want 1", len(entries))
	}
	body, err := os.ReadFile(filepath.Join(cfg.ReportDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if want := "`" + demoStart + "` (skipped: dry-run)"; !strings.Contains(string(body), want) {
		t.Errorf("report is missing preview %q:\n%s", want, body)
	}
}

func TestRunOnceReturnsDiagnosisError(t *testing.T) {
	want := errors.New("nexus unavailable")
	a := agent{
		check: func() watcher.Status { return downStatus() },
		collect: func(watcher.Status) collector.Evidence {
			return collector.Evidence{}
		},
		investigate: func(collector.Evidence, brain.ProbeRunner) (*brain.Investigation, error) {
			return nil, want
		},
		reporter: report.New(&config.Config{ReportDir: t.TempDir()}),
	}
	if err := a.run(true, time.Hour, nil); !errors.Is(err, want) {
		t.Errorf("run() = %v, want wrapped %v", err, want)
	}
}

func TestReinvestigatesOnceWhenRecoveryFails(t *testing.T) {
	const restart = "docker restart vigild-demo-app"
	cfg := &config.Config{DryRun: true, Allowlist: []string{demoStart, restart}, ReportDir: t.TempDir()}

	var reinvestigated *brain.Prior
	a := agent{
		check:   func() watcher.Status { return downStatus() },
		collect: func(watcher.Status) collector.Evidence { return collector.Evidence{Reason: "down"} },
		probe:   func(string) string { return "" },
		investigate: func(collector.Evidence, brain.ProbeRunner) (*brain.Investigation, error) {
			return investigation("first: container stopped", demoStart), nil
		},
		reinvestigate: func(ev collector.Evidence, prior brain.Prior, _ brain.ProbeRunner) (*brain.Investigation, error) {
			reinvestigated = &prior
			return investigation("second: restart instead", restart), nil
		},
		execute:  executor.New(cfg).Execute,
		verify:   func() bool { return false },
		reporter: report.New(cfg),
	}

	if err := a.handleFailure(downStatus(), false); err != nil {
		t.Fatal(err)
	}
	if reinvestigated == nil {
		t.Fatal("reinvestigate was never called after failed recovery")
	}
	if reinvestigated.Diagnosis != "first: container stopped" {
		t.Errorf("prior diagnosis = %q, want the first diagnosis", reinvestigated.Diagnosis)
	}
	if len(reinvestigated.Actions) != 1 ||
		reinvestigated.Actions[0].Command != demoStart ||
		!strings.Contains(reinvestigated.Actions[0].Outcome, "dry-run") {
		t.Errorf("prior actions = %+v, want the first plan's outcome", reinvestigated.Actions)
	}

	entries, err := os.ReadDir(cfg.ReportDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("reports = %d, want 1", len(entries))
	}
	body, err := os.ReadFile(filepath.Join(cfg.ReportDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Retry after failed recovery",
		"second: restart instead",
		"`" + demoStart + "` (skipped: dry-run)",
		"`" + restart + "` (skipped: dry-run)",
		"Recovery not verified",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("report missing %q:\n%s", want, body)
		}
	}
}

func TestNoReinvestigationWhenRecoverySucceeds(t *testing.T) {
	cfg := &config.Config{DryRun: true, Allowlist: []string{demoStart}, ReportDir: t.TempDir()}
	a := agent{
		check:   func() watcher.Status { return downStatus() },
		collect: func(watcher.Status) collector.Evidence { return collector.Evidence{Reason: "down"} },
		probe:   func(string) string { return "" },
		investigate: func(collector.Evidence, brain.ProbeRunner) (*brain.Investigation, error) {
			return investigation("container stopped", demoStart), nil
		},
		reinvestigate: func(collector.Evidence, brain.Prior, brain.ProbeRunner) (*brain.Investigation, error) {
			t.Fatal("reinvestigate must not run after verified recovery")
			return nil, nil
		},
		execute:  executor.New(cfg).Execute,
		verify:   func() bool { return true },
		reporter: report.New(cfg),
	}
	if err := a.handleFailure(downStatus(), false); err != nil {
		t.Fatal(err)
	}
}

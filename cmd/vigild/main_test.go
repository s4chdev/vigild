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
	const command = "docker start vigild-demo-app"
	cfg := &config.Config{DryRun: true, RequireApproval: true, Allowlist: []string{command}, ReportDir: t.TempDir()}
	checks, diagnoses := 0, 0
	a := agent{
		check: func() watcher.Status {
			checks++
			return watcher.Status{At: time.Now(), Reason: "demo is down"}
		},
		collect: func(status watcher.Status) collector.Evidence {
			return collector.Evidence{At: status.At, Reason: status.Reason, ExitState: "exited exit=0"}
		},
		diagnose: func(ev collector.Evidence) (*brain.Plan, error) {
			diagnoses++
			if ev.ExitState != "exited exit=0" {
				t.Fatalf("diagnosis exit state = %q", ev.ExitState)
			}
			return &brain.Plan{Diagnosis: "vigild-demo-app stopped", Commands: []string{command}}, nil
		},
		execute:  executor.New(cfg).Execute,
		reporter: report.New(cfg),
	}

	if err := a.run(true, time.Hour, nil); err != nil {
		t.Fatal(err)
	}
	if checks != 1 || diagnoses != 1 {
		t.Errorf("health checks = %d and diagnoses = %d, want one each", checks, diagnoses)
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
	if want := "`" + command + "` (skipped: dry-run)"; !strings.Contains(string(body), want) {
		t.Errorf("report is missing preview %q:\n%s", want, body)
	}
}

func TestRunOnceReturnsDiagnosisError(t *testing.T) {
	want := errors.New("nexus unavailable")
	a := agent{
		check: func() watcher.Status {
			return watcher.Status{At: time.Now(), Reason: "demo is down"}
		},
		collect: func(watcher.Status) collector.Evidence { return collector.Evidence{} },
		diagnose: func(collector.Evidence) (*brain.Plan, error) {
			return nil, want
		},
		reporter: report.New(&config.Config{ReportDir: t.TempDir()}),
	}
	if err := a.run(true, time.Hour, nil); !errors.Is(err, want) {
		t.Errorf("run() = %v, want wrapped %v", err, want)
	}
}

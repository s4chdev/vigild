package report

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
	"github.com/s4chdev/vigild/internal/watcher"
)

func TestSaveRecoveredIncidentTimeline(t *testing.T) {
	r := New(&config.Config{ReportDir: t.TempDir()})
	detectedAt := time.Now().Add(-3 * time.Second)
	i := r.Start(watcher.Status{At: detectedAt, Reason: "demo is down"})
	i.AddEvidence(collector.Evidence{Logs: "demo log"})
	i.AddInvestigation(&brain.Investigation{
		Plan: &brain.Plan{
			Diagnosis:   "Demo stopped",
			Hypotheses:  []string{"container was stopped", "host rebooted"},
			ServedModel: "served-model",
			Postmortem:  "Document stop",
		},
		Rounds: []brain.Round{
			{Kind: "evidence", ServedModel: "served-model", Latency: 120 * time.Millisecond, Hypothesis: "container stopped", Requested: []string{"docker_state:vigild-demo-app"}},
			{Kind: "plan", ServedModel: "served-model", Latency: 180 * time.Millisecond},
		},
	})
	i.AddResults([]executor.Result{{Command: "docker start vigild-demo-app"}})
	i.Finish(true)

	markdown := readReport(t, r, i)
	want := []string{
		"- Detection to recovery: " + i.verifiedAt.Sub(detectedAt).Round(time.Millisecond).String(),
		"## Timeline",
		"- " + detectedAt.Format(time.RFC3339Nano) + " — Failure detected",
		"- " + i.timeline[0].at.Format(time.RFC3339Nano) + " — Evidence collected",
		"- " + i.timeline[1].at.Format(time.RFC3339Nano) + " — Nexus investigation finished (2 call(s), 1 evidence request(s))",
		"- " + i.timeline[2].at.Format(time.RFC3339Nano) + " — Fix plan processed",
		"- " + i.verifiedAt.Format(time.RFC3339Nano) + " — Recovery verified",
		"## Nexus rounds",
		"Round 1: evidence request: docker_state:vigild-demo-app — hypothesis: container stopped — served model served-model, latency 120ms",
		"Round 2: final plan — served model served-model, latency 180ms",
		"Total Nexus time: 300ms across 2 call(s)",
		"- Nexus served model: served-model",
		"1. container was stopped",
		"2. host rebooted",
		"docker start vigild-demo-app",
		"Document stop",
		"demo log",
	}
	for _, line := range want {
		_, after, ok := strings.Cut(markdown, line)
		if !ok {
			t.Fatalf("missing report text %q after previous event:\n%s", line, markdown)
		}
		markdown = after
	}
}

func TestSaveWithoutVerifiedRecovery(t *testing.T) {
	for _, tt := range []struct {
		name  string
		close func(*Incident)
		want  []string
	}{
		{name: "unhealthy", close: func(i *Incident) {
			i.AddInvestigation(&brain.Investigation{Plan: &brain.Plan{}})
			i.Finish(false)
		}, want: []string{"Recovery not verified", "Nexus served model: unavailable"}},
		{name: "diagnosis error", close: func(i *Incident) {
			i.Fail(errors.New("nexus request failed"))
		}, want: []string{"Diagnosis failed", "nexus request failed"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := New(&config.Config{ReportDir: t.TempDir()})
			i := r.Start(watcher.Status{At: time.Now()})
			tt.close(i)
			markdown := readReport(t, r, i)
			if strings.Contains(markdown, "Detection to recovery:") {
				t.Errorf("reported a recovery duration without verified recovery:\n%s", markdown)
			}
			for _, want := range tt.want {
				if !strings.Contains(markdown, want) {
					t.Errorf("missing report text %q:\n%s", want, markdown)
				}
			}
		})
	}
}

func TestSaveRecordsReinvestigationAfterFailedRecovery(t *testing.T) {
	r := New(&config.Config{ReportDir: t.TempDir()})
	i := r.Start(watcher.Status{At: time.Now(), Reason: "still down"})
	i.AddInvestigation(&brain.Investigation{
		Plan:   &brain.Plan{Diagnosis: "first diagnosis", ServedModel: "model-a"},
		Rounds: []brain.Round{{Kind: "plan", ServedModel: "model-a", Latency: 50 * time.Millisecond}},
	})
	i.AddResults([]executor.Result{{Command: "docker start vigild-demo-app", Err: "exit status 1"}})
	i.AddReinvestigation(&brain.Investigation{
		Plan:   &brain.Plan{Diagnosis: "second diagnosis", ServedModel: "model-b"},
		Rounds: []brain.Round{{Kind: "plan", ServedModel: "model-b", Latency: 70 * time.Millisecond}},
	})
	i.AddRetryResults([]executor.Result{{Command: "docker restart vigild-demo-app"}})
	i.Finish(true)

	markdown := readReport(t, r, i)
	for _, want := range []string{
		"Recovery failed; Nexus reinvestigated with fresh evidence",
		"Retry fix plan processed",
		"## Retry after failed recovery",
		"second diagnosis",
		"docker restart vigild-demo-app",
		"Round 2: final plan — served model model-b, latency 70ms",
		"Total Nexus time: 120ms across 2 call(s)",
	} {
		if !strings.Contains(markdown, want) {
			t.Errorf("missing report text %q:\n%s", want, markdown)
		}
	}
}

func TestSaveReturnsWriteError(t *testing.T) {
	// A regular file where the report directory should be makes
	// MkdirAll fail; Save must report that, not return a phantom path.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := New(&config.Config{ReportDir: filepath.Join(blocked, "incidents")})
	i := r.Start(watcher.Status{At: time.Now()})
	if path, err := r.Save(i); err == nil {
		t.Fatalf("Save() = %q, nil; want a directory creation error", path)
	}
}

func readReport(t *testing.T, r *Reporter, i *Incident) string {
	t.Helper()
	path, err := r.Save(i)
	if err != nil {
		t.Fatal(err)
	}
	markdown, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(markdown)
}

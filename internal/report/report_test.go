package report

import (
	"errors"
	"os"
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
	i.AddPlan(&brain.Plan{Diagnosis: "Demo stopped", ServedModel: "served-model", Postmortem: "Document stop"})
	i.AddResults([]executor.Result{{Command: "docker start vigild-demo-app"}})
	i.Finish(true)

	markdown := readReport(t, r.Save(i))
	want := []string{
		"- Detection to recovery: " + i.verifiedAt.Sub(detectedAt).Round(time.Millisecond).String(),
		"## Timeline",
		"- " + detectedAt.Format(time.RFC3339Nano) + " — Failure detected",
		"- " + i.timeline[0].at.Format(time.RFC3339Nano) + " — Evidence collected",
		"- " + i.timeline[1].at.Format(time.RFC3339Nano) + " — Nexus diagnosis and fix plan received",
		"- " + i.timeline[2].at.Format(time.RFC3339Nano) + " — Fix plan processed",
		"- " + i.verifiedAt.Format(time.RFC3339Nano) + " — Recovery verified",
		"- Nexus served model: served-model",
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
			i.AddPlan(&brain.Plan{})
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
			markdown := readReport(t, r.Save(i))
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

func readReport(t *testing.T, path string) string {
	t.Helper()
	markdown, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(markdown)
}

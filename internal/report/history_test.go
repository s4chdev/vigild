package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s4chdev/vigild/internal/brain"
	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/watcher"
)

func saveIncident(t *testing.T, r *Reporter, at time.Time, reason string, recovered bool, latencies ...time.Duration) string {
	t.Helper()
	i := r.Start(watcher.Status{At: at, Reason: reason})
	inv := &brain.Investigation{Plan: &brain.Plan{Diagnosis: "test", ServedModel: "model-a"}}
	for _, d := range latencies {
		inv.Rounds = append(inv.Rounds, brain.Round{Kind: "plan", ServedModel: "model-a", Latency: d})
	}
	i.AddInvestigation(inv)
	i.Finish(recovered)
	path, err := r.Save(i)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSaveCollisionProofAndIndex(t *testing.T) {
	dir := t.TempDir()
	r := New(&config.Config{ReportDir: dir})
	at := time.Date(2026, 12, 16, 21, 0, 0, 123456789, time.UTC)
	first := saveIncident(t, r, at, "first", true, 100*time.Millisecond)
	second := saveIncident(t, r, at, "second", false, 200*time.Millisecond)
	if first == second {
		t.Fatalf("same-instant incidents collided on %s", first)
	}
	for _, path := range []string{first, second} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("report %s missing: %v", path, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, IndexName))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("index lines = %d, want 2:\n%s", len(lines), data)
	}
	var entry Entry
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Reason != "first" || !entry.Recovered || entry.NexusCalls != 1 ||
		entry.TotalNexusTime != "100ms" || entry.Report != filepath.Base(first) ||
		entry.DetectionToRecovery == "" {
		t.Errorf("index entry = %+v, want the first recovered incident with its recorded numbers", entry)
	}
}

func TestSaveIndexFailureSurfacedReportKept(t *testing.T) {
	dir := t.TempDir()
	// A directory where index.jsonl should be makes the append fail.
	if err := os.Mkdir(filepath.Join(dir, IndexName), 0o755); err != nil {
		t.Fatal(err)
	}
	r := New(&config.Config{ReportDir: dir})
	i := r.Start(watcher.Status{At: time.Now(), Reason: "down"})
	path, err := r.Save(i)
	if err == nil {
		t.Fatal("Save() error = nil, want the index failure surfaced")
	}
	if !strings.Contains(err.Error(), "appending incident index") {
		t.Errorf("Save() error = %v, want it to name the index append", err)
	}
	if path == "" {
		t.Fatal("Save() path is empty, want the saved report path")
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Errorf("report was lost when indexing failed: %v", statErr)
	}
}

func TestLoadHistoryNewestFirstFromIndex(t *testing.T) {
	dir := t.TempDir()
	r := New(&config.Config{ReportDir: dir})
	base := time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)
	saveIncident(t, r, base, "older", true, 100*time.Millisecond)
	saveIncident(t, r, base.Add(time.Hour), "newer", false, 300*time.Millisecond)

	entries, err := LoadHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Reason != "newer" || entries[1].Reason != "older" {
		t.Fatalf("history = %+v, want newer first", entries)
	}
	out := FormatHistory(entries)
	if !strings.Contains(out, "recovery not verified") || !strings.Contains(out, "nexus_calls=1") {
		t.Errorf("FormatHistory missing facts:\n%s", out)
	}
}

func TestLoadHistoryFallsBackToReports(t *testing.T) {
	dir := t.TempDir()
	// Pre-index report, old em dash round format included: history
	// must still read reports written before this batch.
	old := "# Incident 2026-12-16T10:00:00Z\n\n" +
		"- Detected: 2026-12-16T10:00:00Z\n- Reason: container stopped\n- Recovered: true\n" +
		"- Detection to recovery: 4.2s\n\n## Nexus rounds\n\n" +
		"- Round 1: final plan \u2014 served model model-a, latency 250ms\n" +
		"\n- Total Nexus time: 250ms across 1 call(s)\n"
	if err := os.WriteFile(filepath.Join(dir, "incident-20261216-100000.md"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := LoadHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1 from fallback scan", len(entries))
	}
	e := entries[0]
	if e.Reason != "container stopped" || !e.Recovered || e.NexusCalls != 1 ||
		e.TotalNexusTime != "250ms" || e.DetectionToRecovery != "4.2s" {
		t.Errorf("fallback entry = %+v, want facts parsed from the old report", e)
	}
}

func TestHistoryAndStatsMissingOrEmptyDir(t *testing.T) {
	for _, dir := range []string{filepath.Join(t.TempDir(), "does-not-exist"), t.TempDir()} {
		entries, err := LoadHistory(dir)
		if err != nil || len(entries) != 0 {
			t.Errorf("LoadHistory(%s) = %v, %v; want empty, nil", dir, entries, err)
		}
		stats, err := LoadStats(dir)
		if err != nil || stats.Incidents != 0 {
			t.Errorf("LoadStats(%s) = %+v, %v; want zero, nil", dir, stats, err)
		}
		if md := stats.Markdown(dir); !strings.Contains(md, "No incidents recorded") {
			t.Errorf("empty stats markdown = %q, want a plain no-incidents line", md)
		}
	}
	if got := FormatHistory(nil); !strings.Contains(got, "No incidents") {
		t.Errorf("FormatHistory(nil) = %q", got)
	}
}

func TestLoadStatsFromReports(t *testing.T) {
	dir := t.TempDir()
	r := New(&config.Config{ReportDir: dir})
	base := time.Now().Add(-time.Hour)
	// Round latencies 100, 300, 200 ms: total 600ms, median 200ms.
	saveIncident(t, r, base, "one", true, 100*time.Millisecond, 300*time.Millisecond)
	saveIncident(t, r, base.Add(time.Minute), "two", false, 200*time.Millisecond)

	stats, err := LoadStats(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Incidents != 2 || stats.Recovered != 1 || stats.NexusCalls != 3 {
		t.Errorf("stats = %+v, want 2 incidents, 1 recovered, 3 calls", stats)
	}
	if stats.TotalNexusTime != 600*time.Millisecond {
		t.Errorf("total Nexus time = %s, want 600ms", stats.TotalNexusTime)
	}
	if !stats.HasRoundLatency || stats.MedianRoundLatency != 200*time.Millisecond {
		t.Errorf("median round latency = %s (recorded %v), want 200ms", stats.MedianRoundLatency, stats.HasRoundLatency)
	}
	if !stats.HasDetectionRecovery {
		t.Error("median detection to recovery missing, want the recovered incident counted")
	}
	md := stats.Markdown(dir)
	for _, want := range []string{
		"- Incidents: 2", "- Recovered: 1 of 2", "- Nexus calls: 3",
		"- Total recorded Nexus time: 600ms", "- Median Nexus round latency: 200ms",
		"- Median detection to recovery:",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("stats markdown missing %q:\n%s", want, md)
		}
	}
}

func TestPreRoundsReportCountsServedModelCalls(t *testing.T) {
	dir := t.TempDir()
	// Report from before per-round recording: no round lines, only a
	// served-model line. The call happened, latency was not recorded,
	// so stats must count the call without inventing a latency.
	old := "# Incident 2026-12-16T09:46:04Z\n\n" +
		"- Detected: 2026-12-16T09:46:04Z\n- Reason: nginx config test failed\n- Recovered: true\n" +
		"- Detection to recovery: 12s\n\n## Diagnosis\n\nBad config (confidence: high)\n\n" +
		"- Nexus served model: deepseek-v4p1-flash-1214-ultrafast\n"
	if err := os.WriteFile(filepath.Join(dir, "incident-20261216-094604.md"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	// A newer indexed incident must not hide the pre-index one.
	r := New(&config.Config{ReportDir: dir})
	saveIncident(t, r, time.Date(2026, 12, 16, 21, 30, 0, 0, time.UTC), "newer", true, 2*time.Second, 2559*time.Millisecond)

	entries, err := LoadHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("history entries = %d, want pre-index and indexed incidents merged", len(entries))
	}
	oldEntry := entries[1]
	if oldEntry.NexusCalls != 1 || oldEntry.TotalNexusTime != "" {
		t.Errorf("pre-rounds entry = %+v, want 1 call with no recorded time", oldEntry)
	}
	if out := FormatHistory(entries); !strings.Contains(out, "nexus_time=not recorded") {
		t.Errorf("history must say latency was not recorded, not imply zero:\n%s", out)
	}

	stats, err := LoadStats(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.NexusCalls != 3 || stats.CallsWithLatency != 2 {
		t.Errorf("stats calls = %d (%d with latency), want 3 (2 with latency)", stats.NexusCalls, stats.CallsWithLatency)
	}
	if stats.TotalNexusTime != 4559*time.Millisecond {
		t.Errorf("total recorded Nexus time = %s, want 4.559s from the timed rounds only", stats.TotalNexusTime)
	}
	md := stats.Markdown(dir)
	if !strings.Contains(md, "- Nexus calls: 3 (2 with recorded latency") {
		t.Errorf("stats markdown must qualify the call count:\n%s", md)
	}
}

func TestStatsSeparatesDryRunPreviews(t *testing.T) {
	dir := t.TempDir()
	reports := map[string]string{
		// Earlier Nginx dry run: served-model line, actions skipped.
		"incident-20261216-090000.md": "- Detected: 2026-12-16T09:00:00Z\n- Reason: nginx config test failed\n- Recovered: false\n\n" +
			"- Nexus served model: model-a\n\n## Actions\n\n- `docker exec vigild-demo-app nginx -t` (skipped: dry-run)\n",
		"incident-20261216-094604.md": "- Detected: 2026-12-16T09:46:04Z\n- Reason: nginx config test failed\n- Recovered: true\n" +
			"- Detection to recovery: 12s\n\n- Nexus served model: model-a\n",
		"incident-20261216-094659.md": "- Detected: 2026-12-16T09:46:59Z\n- Reason: health check failed\n- Recovered: true\n" +
			"- Detection to recovery: 9s\n\n- Nexus served model: model-a\n",
	}
	for name, body := range reports {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := New(&config.Config{ReportDir: dir})
	saveIncident(t, r, time.Date(2026, 12, 16, 21, 30, 0, 0, time.UTC), "dashboard heal", true, 2*time.Second, 2559*time.Millisecond)

	stats, err := LoadStats(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Incidents != 3 || stats.DryRuns != 1 || stats.Recovered != 3 {
		t.Errorf("stats = %+v, want 3 incidents, 1 dry-run preview, 3 recovered", stats)
	}
	if stats.NexusCalls != 5 || stats.CallsWithLatency != 2 || stats.TotalNexusTime != 4559*time.Millisecond {
		t.Errorf("calls = %d (%d timed), time %s; want 5 (2 timed), 4.559s",
			stats.NexusCalls, stats.CallsWithLatency, stats.TotalNexusTime)
	}
	md := stats.Markdown(dir)
	for _, want := range []string{"- Incidents: 3", "- Dry-run previews: 1", "- Recovered: 3 of 3"} {
		if !strings.Contains(md, want) {
			t.Errorf("stats markdown missing %q:\n%s", want, md)
		}
	}
	entries, err := LoadHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if out := FormatHistory(entries); !strings.Contains(out, "dry-run preview") {
		t.Errorf("history must label the preview, not call it unrecovered:\n%s", out)
	}
}

func TestStatsOutcomeBreakdown(t *testing.T) {
	dir := t.TempDir()
	reports := map[string]string{
		"incident-20261216-080000.md": "- Detected: 2026-12-16T08:00:00Z\n- Reason: down\n- Recovered: false\n\n## Error\n\nnexus: connection refused\n",
		"incident-20261216-081000.md": "- Detected: 2026-12-16T08:10:00Z\n- Reason: down\n- Recovered: false\n\n## Actions\n\n- `docker restart other-app` (skipped: blocked: not on allowlist)\n",
		"incident-20261216-082000.md": "- Detected: 2026-12-16T08:20:00Z\n- Reason: down\n- Recovered: false\n\n## Actions\n\n- `docker start vigild-demo-app` (skipped: not approved)\n",
		"incident-20261216-083000.md": "- Detected: 2026-12-16T08:30:00Z\n- Reason: down\n- Recovered: false\n\n## Actions\n\n- `docker start vigild-demo-app` (error: exit status 1)\n",
		"incident-20261216-084000.md": "- Detected: 2026-12-16T08:40:00Z\n- Reason: down\n- Recovered: true\n- Detection to recovery: 9s\n",
	}
	for name, body := range reports {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := LoadStats(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Incidents != 5 || stats.Recovered != 1 {
		t.Errorf("stats = %+v, want 5 incidents, 1 recovered", stats)
	}
	for _, outcome := range []string{"diagnosis failed", "plan blocked", "not approved", "command failed"} {
		if stats.Outcomes[outcome] != 1 {
			t.Errorf("outcomes[%q] = %d, want 1 (all: %v)", outcome, stats.Outcomes[outcome], stats.Outcomes)
		}
	}
	md := stats.Markdown(dir)
	want := "- Not recovered: 4 (diagnosis failed: 1, plan blocked: 1, not approved: 1, command failed: 1)"
	if !strings.Contains(md, want) {
		t.Errorf("stats markdown missing %q:\n%s", want, md)
	}
	entries, err := LoadHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := FormatHistory(entries)
	for _, label := range []string{"diagnosis failed", "plan blocked", "not approved", "command failed", "recovered in 9s"} {
		if !strings.Contains(out, label) {
			t.Errorf("history missing outcome label %q:\n%s", label, out)
		}
	}
}

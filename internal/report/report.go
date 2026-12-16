package report

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/s4chdev/vigild/internal/brain"
	"github.com/s4chdev/vigild/internal/collector"
	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/executor"
	"github.com/s4chdev/vigild/internal/watcher"
)

type Incident struct {
	StartedAt time.Time
	Reason    string
	Evidence  collector.Evidence
	Plan      *brain.Plan
	Results   []executor.Result
	Recovered bool
	DryRun    bool // plan preview only, nothing executed
	Err       error

	// Investigation records the multi-round Nexus diagnosis; Retry is
	// set when recovery failed once and Nexus reinvestigated.
	Investigation *brain.Investigation
	Retry         *retry

	verifiedAt time.Time
	timeline   []event
}

type retry struct {
	Investigation *brain.Investigation
	Results       []executor.Result
}

type event struct {
	at          time.Time
	description string
}

type Reporter struct{ cfg *config.Config }

func New(cfg *config.Config) *Reporter { return &Reporter{cfg: cfg} }

func (r *Reporter) Start(status watcher.Status) *Incident {
	return &Incident{StartedAt: status.At, Reason: status.Reason, DryRun: r.cfg.DryRun}
}

func (i *Incident) AddEvidence(ev collector.Evidence) {
	i.Evidence = ev
	i.timeline = append(i.timeline, event{time.Now(), "Evidence collected"})
}

func (i *Incident) AddInvestigation(inv *brain.Investigation) {
	i.Investigation = inv
	if inv != nil && inv.Plan != nil {
		i.Plan = inv.Plan
	}
	var rounds []brain.Round
	if inv != nil {
		rounds = inv.Rounds
	}
	requests := 0
	for _, r := range rounds {
		if r.Kind == "evidence" {
			requests++
		}
	}
	description := fmt.Sprintf("Nexus investigation finished (%d call(s), %d evidence request(s))",
		len(rounds), requests)
	i.timeline = append(i.timeline, event{time.Now(), description})
}

// AddReinvestigation records the second diagnosis after a failed
// remediation, before the retry plan runs.
func (i *Incident) AddReinvestigation(inv *brain.Investigation) {
	i.Retry = &retry{Investigation: inv}
	i.timeline = append(i.timeline, event{time.Now(), "Recovery failed; Nexus reinvestigated with fresh evidence"})
}

func (i *Incident) AddResults(res []executor.Result) {
	i.Results = res
	i.timeline = append(i.timeline, event{time.Now(), "Fix plan processed"})
}

func (i *Incident) AddRetryResults(res []executor.Result) {
	if i.Retry == nil {
		i.Retry = &retry{}
	}
	i.Retry.Results = res
	i.timeline = append(i.timeline, event{time.Now(), "Retry fix plan processed"})
}

func (i *Incident) Finish(recovered bool) {
	i.Recovered = recovered
	i.verifiedAt = time.Now()
	description := "Recovery not verified"
	if recovered {
		description = "Recovery verified"
	}
	i.timeline = append(i.timeline, event{i.verifiedAt, description})
}

func (i *Incident) Fail(err error) {
	i.Err = err
	i.timeline = append(i.timeline, event{time.Now(), "Diagnosis failed"})
}

func investigationRounds(i *Incident) []brain.Round {
	if i.Investigation == nil {
		return nil
	}
	rounds := i.Investigation.Rounds
	if i.Retry != nil && i.Retry.Investigation != nil {
		rounds = append(append([]brain.Round{}, rounds...), i.Retry.Investigation.Rounds...)
	}
	return rounds
}

// Save writes the incident timeline as markdown and returns its path.
// A failure to create the directory or write the file is returned, not
// swallowed: an incident report that silently vanished is worse than an
// error the operator can see.
func (r *Reporter) Save(i *Incident) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "# Incident %s\n\n", i.StartedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "- Detected: %s\n- Reason: %s\n- Recovered: %v\n",
		i.StartedAt.Format(time.RFC3339Nano), i.Reason, i.Recovered)
	if i.DryRun {
		b.WriteString("- Dry run: true (plan preview, nothing executed)\n")
	}
	if i.Recovered && !i.verifiedAt.IsZero() {
		fmt.Fprintf(&b, "- Detection to recovery: %s\n", i.verifiedAt.Sub(i.StartedAt).Round(time.Millisecond))
	}
	fmt.Fprintf(&b, "\n## Timeline\n\n- %s: Failure detected\n", i.StartedAt.Format(time.RFC3339Nano))
	for _, event := range i.timeline {
		fmt.Fprintf(&b, "- %s: %s\n", event.at.Format(time.RFC3339Nano), event.description)
	}
	b.WriteString("\n")
	if i.Err != nil {
		fmt.Fprintf(&b, "## Error\n\n%v\n", i.Err)
	}
	writeRounds(&b, investigationRounds(i))
	if i.Plan != nil {
		writePlan(&b, i.Plan, i.Results)
	}
	if i.Retry != nil && i.Retry.Investigation != nil && i.Retry.Investigation.Plan != nil {
		b.WriteString("\n## Retry after failed recovery\n\n")
		writePlan(&b, i.Retry.Investigation.Plan, i.Retry.Results)
	}
	fmt.Fprintf(&b, "\n## Evidence\n\n```\n%s\n```\n", i.Evidence.Logs)

	if err := os.MkdirAll(r.cfg.ReportDir, 0o755); err != nil {
		return "", fmt.Errorf("create report dir %s: %w", r.cfg.ReportDir, err)
	}
	// Nanosecond timestamp plus exclusive create: two incidents in
	// the same second, or even the same instant, never overwrite
	// each other's report.
	base := "incident-" + i.StartedAt.Format("20060102-150405.000000000")
	path := filepath.Join(r.cfg.ReportDir, base+".md")
	for n := 2; ; n++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			path = filepath.Join(r.cfg.ReportDir, fmt.Sprintf("%s-%d.md", base, n))
			continue
		}
		if err != nil {
			return path, fmt.Errorf("write incident report %s: %w", path, err)
		}
		if _, err := f.WriteString(b.String()); err != nil {
			f.Close()
			return path, fmt.Errorf("write incident report %s: %w", path, err)
		}
		if err := f.Close(); err != nil {
			return path, fmt.Errorf("write incident report %s: %w", path, err)
		}
		break
	}
	// The report is saved; the index append must not fail silently,
	// but it also must not lose the report. Return both facts.
	if err := appendIndex(r.cfg.ReportDir, i, path); err != nil {
		return path, fmt.Errorf("report saved to %s but appending incident index failed: %w", path, err)
	}
	return path, nil
}

func writePlan(b *strings.Builder, plan *brain.Plan, results []executor.Result) {
	fmt.Fprintf(b, "## Diagnosis\n\n%s (confidence: %s)\n\n", plan.Diagnosis, plan.Confidence)
	model := plan.ServedModel
	if model == "" {
		model = "unavailable"
	}
	fmt.Fprintf(b, "- Nexus served model: %s\n", model)
	if len(plan.Hypotheses) > 0 {
		b.WriteString("\n### Root causes considered\n\n")
		for n, h := range plan.Hypotheses {
			fmt.Fprintf(b, "%d. %s\n", n+1, h)
		}
	}
	b.WriteString("\n## Actions\n\n")
	for _, res := range results {
		fmt.Fprintf(b, "- `%s`", res.Command)
		if res.Skipped != "" {
			fmt.Fprintf(b, " (skipped: %s)", res.Skipped)
		}
		if res.Err != "" {
			fmt.Fprintf(b, " (error: %s)", res.Err)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "\n## Postmortem draft\n\n%s\n", plan.Postmortem)
}

// writeRounds records every Nexus call with the model that served it and
// its latency: the evidence that this loop actually ran on fast open
// models, not just that one did.
func writeRounds(b *strings.Builder, rounds []brain.Round) {
	if len(rounds) == 0 {
		return
	}
	b.WriteString("\n## Nexus rounds\n\n")
	var total time.Duration
	for n, r := range rounds {
		model := r.ServedModel
		if model == "" {
			model = "unavailable"
		}
		desc := "final plan"
		if r.Kind == "evidence" {
			desc = "evidence request: " + strings.Join(r.Requested, ", ")
			if r.Hypothesis != "" {
				desc += "; hypothesis: " + r.Hypothesis
			}
		}
		fmt.Fprintf(b, "- Round %d: %s; served model %s, latency %s\n",
			n+1, desc, model, r.Latency.Round(time.Millisecond))
		total += r.Latency
	}
	fmt.Fprintf(b, "\n- Total Nexus time: %s across %d call(s)\n", total.Round(time.Millisecond), len(rounds))
}

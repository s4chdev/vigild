package report

import (
	"encoding/json"

	"fmt"
	"github.com/s4chdev/vigild/internal/executor"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// IndexName is the append-only incident index inside the report dir:
// one JSON line per incident, so history and stats do not depend on
// parsing markdown. Older report dirs without an index still work:
// LoadHistory falls back to scanning the incident reports.
const IndexName = "index.jsonl"

// Entry is one incident in the persistent history.
type Entry struct {
	StartedAt            time.Time `json:"started_at"`
	Reason               string    `json:"reason"`
	Recovered            bool      `json:"recovered"`
	DryRun               bool      `json:"dry_run,omitempty"`
	Outcome              string    `json:"outcome,omitempty"` // recovered, dry-run preview, diagnosis failed, plan blocked, not approved, command failed, recovery not verified
	Report               string    `json:"report"`            // filename inside the report dir
	NexusCalls           int       `json:"nexus_calls"`
	TotalNexusTime       string    `json:"total_nexus_time,omitempty"`      // Go duration, e.g. "300ms"
	DetectionToRecovery  string    `json:"detection_to_recovery,omitempty"` // Go duration, only when recovered
	roundLatencies       []time.Duration
	detectionToRecovery  time.Duration
	hasDetectionRecovery bool
}

// appendIndex adds one JSON line for the incident. The caller
// surfaces any error: a report that saved but did not index must
// not fail silently.
func appendIndex(dir string, i *Incident, reportPath string) error {
	rounds := investigationRounds(i)
	var total time.Duration
	for _, r := range rounds {
		total += r.Latency
	}
	entry := Entry{
		StartedAt:      i.StartedAt,
		Reason:         i.Reason,
		Recovered:      i.Recovered,
		DryRun:         i.DryRun,
		Outcome:        incidentOutcome(i),
		Report:         filepath.Base(reportPath),
		NexusCalls:     len(rounds),
		TotalNexusTime: total.Round(time.Millisecond).String(),
	}
	if i.Recovered && !i.verifiedAt.IsZero() {
		entry.DetectionToRecovery = i.verifiedAt.Sub(i.StartedAt).Round(time.Millisecond).String()
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, IndexName), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Close()
}

// incidentOutcome classifies a finished incident for history and
// stats. Unrecovered is not one thing: a blocked plan is the safety
// model working, a diagnosis error is not, and stats must not merge
// them into a single misleading denominator.
func incidentOutcome(i *Incident) string {
	switch {
	case i.DryRun:
		return "dry-run preview"
	case i.Recovered:
		return "recovered"
	case i.Err != nil:
		return "diagnosis failed"
	}
	results := i.Results
	if i.Retry != nil {
		results = append(append([]executor.Result{}, results...), i.Retry.Results...)
	}
	return outcomeFromSkips(func(yield func(skipped, err string) bool) {
		for _, r := range results {
			if !yield(r.Skipped, r.Err) {
				return
			}
		}
	})
}

func outcomeFromSkips(each func(yield func(skipped, err string) bool)) string {
	outcome := "recovery not verified"
	each(func(skipped, err string) bool {
		switch {
		case strings.HasPrefix(skipped, "blocked:") || strings.HasPrefix(skipped, "plan invalid:"):
			outcome = "plan blocked"
			return false
		case skipped == "not approved":
			outcome = "not approved"
			return false
		case err != "":
			outcome = "command failed"
		}
		return true
	})
	return outcome
}

// LoadHistory returns incident history newest first. It reads
// index.jsonl when present and merges in any incident-*.md reports
// the index does not know about, so incidents recorded before the
// index existed do not vanish from history once indexing starts. A
// missing or empty dir is not an error: it returns no entries.
func LoadHistory(dir string) ([]Entry, error) {
	indexPath := filepath.Join(dir, IndexName)
	data, err := os.ReadFile(indexPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var entries []Entry
	indexed := map[string]bool{}
	if err == nil {
		for n, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var entry Entry
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				return nil, fmt.Errorf("parse %s line %d: %w", indexPath, n+1, err)
			}
			entry.fillDurations()
			entries = append(entries, entry)
			indexed[entry.Report] = true
		}
	}
	scanned, err := scanReports(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range scanned {
		if !indexed[entry.Report] {
			entries = append(entries, entry)
		}
	}
	sortNewestFirst(entries)
	return entries, nil
}

func (e *Entry) fillDurations() {
	if d, err := time.ParseDuration(e.DetectionToRecovery); err == nil && e.DetectionToRecovery != "" {
		e.detectionToRecovery = d
		e.hasDetectionRecovery = true
	}
}

func sortNewestFirst(entries []Entry) {
	sort.SliceStable(entries, func(a, b int) bool {
		return entries[a].StartedAt.After(entries[b].StartedAt)
	})
}

// scanReports rebuilds history from incident markdown files. It is
// the fallback for pre-index report dirs and the source for stats,
// which needs per-round latencies the index does not store.
func scanReports(dir string) ([]Entry, error) {
	names, err := filepath.Glob(filepath.Join(dir, "incident-*.md"))
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		entries = append(entries, parseReport(filepath.Base(name), string(data)))
	}
	sortNewestFirst(entries)
	return entries, nil
}

var (
	detectedRe  = regexp.MustCompile(`(?m)^- Detected: (\S+)`)
	reasonRe    = regexp.MustCompile(`(?m)^- Reason: (.*)$`)
	recoveredRe = regexp.MustCompile(`(?m)^- Recovered: (true|false)`)
	detectionRe = regexp.MustCompile(`(?m)^- Detection to recovery: (\S+)`)
	roundRe     = regexp.MustCompile(`(?m)^- Round \d+: .*latency (\S+)\s*$`)
	totalRe     = regexp.MustCompile(`(?m)^- Total Nexus time: (\S+) across (\d+) call`)
	// Reports written before per-round recording have no round lines,
	// only one served-model line per diagnosis. That line is proof a
	// Nexus call happened, just without a recorded latency.
	servedModelRe = regexp.MustCompile(`(?m)^- Nexus served model: (\S+)\s*$`)
	// New reports carry an explicit dry-run header; older previews
	// only show it in the skipped actions.
	dryRunRe = regexp.MustCompile(`(?m)^- Dry run: true|\(skipped: dry-run\)`)
)

// parseReport extracts the recorded facts from one incident report.
// Only numbers actually written in the report are used.
func parseReport(name, body string) Entry {
	entry := Entry{Report: name}
	if m := detectedRe.FindStringSubmatch(body); m != nil {
		if at, err := time.Parse(time.RFC3339Nano, m[1]); err == nil {
			entry.StartedAt = at
		}
	}
	if entry.StartedAt.IsZero() {
		// Old filenames: incident-20060102-150405.md, new ones carry
		// nanoseconds after the seconds. Either way the date and time
		// prefix sorts and displays correctly.
		stamp := strings.TrimSuffix(strings.TrimPrefix(name, "incident-"), ".md")
		if len(stamp) >= len("20060102-150405") {
			if at, err := time.ParseInLocation("20060102-150405", stamp[:len("20060102-150405")], time.Local); err == nil {
				entry.StartedAt = at
			}
		}
	}
	if m := reasonRe.FindStringSubmatch(body); m != nil {
		entry.Reason = strings.TrimSpace(m[1])
	}
	if m := recoveredRe.FindStringSubmatch(body); m != nil {
		entry.Recovered = m[1] == "true"
	}
	entry.DryRun = dryRunRe.MatchString(body)
	entry.Outcome = reportOutcome(entry, body)
	if m := detectionRe.FindStringSubmatch(body); m != nil {
		if d, err := time.ParseDuration(m[1]); err == nil {
			entry.DetectionToRecovery = m[1]
			entry.detectionToRecovery = d
			entry.hasDetectionRecovery = true
		}
	}
	for _, m := range roundRe.FindAllStringSubmatch(body, -1) {
		if d, err := time.ParseDuration(m[1]); err == nil {
			entry.roundLatencies = append(entry.roundLatencies, d)
		}
	}
	entry.NexusCalls = len(entry.roundLatencies)
	if m := totalRe.FindStringSubmatch(body); m != nil {
		entry.TotalNexusTime = m[1]
		if entry.NexusCalls == 0 {
			if n, err := strconv.Atoi(m[2]); err == nil {
				entry.NexusCalls = n
			}
		}
	}
	if entry.NexusCalls == 0 {
		for _, m := range servedModelRe.FindAllStringSubmatch(body, -1) {
			if m[1] != "unavailable" {
				entry.NexusCalls++
			}
		}
	}
	if entry.TotalNexusTime == "" && len(entry.roundLatencies) > 0 {
		var total time.Duration
		for _, d := range entry.roundLatencies {
			total += d
		}
		entry.TotalNexusTime = total.Round(time.Millisecond).String()
	}
	return entry
}

var (
	diagnosisFailedRe = regexp.MustCompile(`(?m)^## Error$|Diagnosis failed`)
	planBlockedRe     = regexp.MustCompile(`\(skipped: (blocked:|plan invalid:)`)
	notApprovedRe     = regexp.MustCompile(`\(skipped: not approved\)`)
	commandFailedRe   = regexp.MustCompile(`\(error: `)
)

// reportOutcome classifies a parsed report the same way
// incidentOutcome classifies a live incident.
func reportOutcome(entry Entry, body string) string {
	switch {
	case entry.DryRun:
		return "dry-run preview"
	case entry.Recovered:
		return "recovered"
	case diagnosisFailedRe.MatchString(body):
		return "diagnosis failed"
	case planBlockedRe.MatchString(body):
		return "plan blocked"
	case notApprovedRe.MatchString(body):
		return "not approved"
	case commandFailedRe.MatchString(body):
		return "command failed"
	default:
		return "recovery not verified"
	}
}

// FormatHistory renders history as plain lines, newest first.
func FormatHistory(entries []Entry) string {
	if len(entries) == 0 {
		return "No incidents recorded yet.\n"
	}
	var b strings.Builder
	for _, e := range entries {
		recovered := e.Outcome
		if recovered == "" {
			recovered = "not recovered"
		}
		if e.Recovered {
			recovered = "recovered"
			if e.DetectionToRecovery != "" {
				recovered += " in " + e.DetectionToRecovery
			}
		}
		fmt.Fprintf(&b, "%s  %s  nexus_calls=%d", e.StartedAt.Format(time.RFC3339), recovered, e.NexusCalls)
		if e.TotalNexusTime != "" {
			fmt.Fprintf(&b, "  nexus_time=%s", e.TotalNexusTime)
		} else if e.NexusCalls > 0 {
			b.WriteString("  nexus_time=not recorded")
		}
		fmt.Fprintf(&b, "  %s", e.Report)
		if e.Reason != "" {
			fmt.Fprintf(&b, "  %s", e.Reason)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Stats is the benchmark summary over recorded incidents. Every
// number comes from incident reports on disk; nothing is estimated
// or compared against an endpoint that was not measured.
type Stats struct {
	Incidents               int // real incidents, dry-run previews excluded
	DryRuns                 int
	Recovered               int
	Outcomes                map[string]int // unrecovered real incidents by outcome
	NexusCalls              int
	CallsWithLatency        int // subset of NexusCalls with a recorded latency
	TotalNexusTime          time.Duration
	MedianRoundLatency      time.Duration
	HasRoundLatency         bool
	MedianDetectionRecovery time.Duration
	HasDetectionRecovery    bool
}

// LoadStats parses the incident reports in dir. A missing or empty
// dir yields zero stats, not an error.
func LoadStats(dir string) (Stats, error) {
	entries, err := scanReports(dir)
	if err != nil {
		return Stats{}, err
	}
	var stats Stats
	var latencies, recoveries []time.Duration
	for _, e := range entries {
		if e.DryRun {
			stats.DryRuns++
		} else {
			stats.Incidents++
			if e.Recovered {
				stats.Recovered++
			} else {
				if stats.Outcomes == nil {
					stats.Outcomes = map[string]int{}
				}
				stats.Outcomes[e.Outcome]++
			}
		}
		stats.NexusCalls += e.NexusCalls
		stats.CallsWithLatency += len(e.roundLatencies)
		for _, d := range e.roundLatencies {
			latencies = append(latencies, d)
			stats.TotalNexusTime += d
		}
		if e.hasDetectionRecovery {
			recoveries = append(recoveries, e.detectionToRecovery)
		}
	}
	if len(latencies) > 0 {
		stats.MedianRoundLatency = median(latencies)
		stats.HasRoundLatency = true
	}
	if len(recoveries) > 0 {
		stats.MedianDetectionRecovery = median(recoveries)
		stats.HasDetectionRecovery = true
	}
	return stats, nil
}

func median(values []time.Duration) time.Duration {
	sorted := append([]time.Duration{}, values...)
	sort.Slice(sorted, func(a, b int) bool { return sorted[a] < sorted[b] })
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// Markdown renders the stats as a markdown summary suitable for a
// README or submission. Missing measurements say so instead of
// printing a misleading zero.
func (s Stats) Markdown(dir string) string {
	var b strings.Builder
	b.WriteString("## vigild incident stats\n\n")
	if s.Incidents == 0 && s.DryRuns == 0 {
		fmt.Fprintf(&b, "No incidents recorded in %s yet.\n", dir)
		return b.String()
	}
	fmt.Fprintf(&b, "- Incidents: %d\n", s.Incidents)
	if s.DryRuns > 0 {
		fmt.Fprintf(&b, "- Dry-run previews: %d (plan only, nothing executed, not counted above)\n", s.DryRuns)
	}
	fmt.Fprintf(&b, "- Recovered: %d of %d\n", s.Recovered, s.Incidents)
	if unrecovered := s.Incidents - s.Recovered; unrecovered > 0 && len(s.Outcomes) > 0 {
		parts := []string{}
		for _, outcome := range []string{"diagnosis failed", "plan blocked", "not approved", "command failed", "recovery not verified"} {
			if n := s.Outcomes[outcome]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s: %d", outcome, n))
			}
		}
		fmt.Fprintf(&b, "- Not recovered: %d (%s)\n", unrecovered, strings.Join(parts, ", "))
	}
	if s.CallsWithLatency < s.NexusCalls {
		fmt.Fprintf(&b, "- Nexus calls: %d (%d with recorded latency, earlier reports recorded the served model only)\n",
			s.NexusCalls, s.CallsWithLatency)
	} else {
		fmt.Fprintf(&b, "- Nexus calls: %d\n", s.NexusCalls)
	}
	fmt.Fprintf(&b, "- Total recorded Nexus time: %s\n", s.TotalNexusTime.Round(time.Millisecond))
	if s.HasRoundLatency {
		fmt.Fprintf(&b, "- Median Nexus round latency: %s\n", s.MedianRoundLatency.Round(time.Millisecond))
	} else {
		b.WriteString("- Median Nexus round latency: not recorded\n")
	}
	if s.HasDetectionRecovery {
		fmt.Fprintf(&b, "- Median detection to recovery: %s\n", s.MedianDetectionRecovery.Round(time.Millisecond))
	} else {
		b.WriteString("- Median detection to recovery: not recorded\n")
	}
	return b.String()
}

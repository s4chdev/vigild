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
	Err       error
}

type Reporter struct{ cfg *config.Config }

func New(cfg *config.Config) *Reporter { return &Reporter{cfg: cfg} }

func (r *Reporter) Start(status watcher.Status) *Incident {
	return &Incident{StartedAt: status.At, Reason: status.Reason}
}

func (i *Incident) AddEvidence(ev collector.Evidence) { i.Evidence = ev }
func (i *Incident) AddPlan(p *brain.Plan)              { i.Plan = p }
func (i *Incident) AddResults(res []executor.Result)   { i.Results = res }
func (i *Incident) Finish(recovered bool)              { i.Recovered = recovered }
func (i *Incident) Fail(err error)                     { i.Err = err }

// Save writes the incident timeline as markdown and returns its path.
func (r *Reporter) Save(i *Incident) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Incident %s\n\n", i.StartedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "- Detected: %s\n- Reason: %s\n- Recovered: %v\n\n",
		i.StartedAt.Format("15:04:05"), i.Reason, i.Recovered)
	if i.Err != nil {
		fmt.Fprintf(&b, "## Error\n\n%v\n", i.Err)
	}
	if i.Plan != nil {
		fmt.Fprintf(&b, "## Diagnosis\n\n%s (confidence: %s)\n\n", i.Plan.Diagnosis, i.Plan.Confidence)
		b.WriteString("## Actions\n\n")
		for _, res := range i.Results {
			fmt.Fprintf(&b, "- `%s`", res.Command)
			if res.Skipped != "" {
				fmt.Fprintf(&b, " (skipped: %s)", res.Skipped)
			}
			if res.Err != "" {
				fmt.Fprintf(&b, " (error: %s)", res.Err)
			}
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "\n## Postmortem draft\n\n%s\n", i.Plan.Postmortem)
	}
	fmt.Fprintf(&b, "\n## Evidence\n\n```\n%s\n```\n", i.Evidence.Logs)

	_ = os.MkdirAll(r.cfg.ReportDir, 0o755)
	path := filepath.Join(r.cfg.ReportDir,
		"incident-"+i.StartedAt.Format("20060102-150405")+".md")
	_ = os.WriteFile(path, []byte(b.String()), 0o644)
	return path
}

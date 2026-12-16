// Command vigild watches a service, diagnoses failure with Nexus,
// proposes a fix, executes it with approval, and verifies recovery.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/s4chdev/vigild/internal/brain"
	"github.com/s4chdev/vigild/internal/collector"
	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/dashboard"
	"github.com/s4chdev/vigild/internal/executor"
	"github.com/s4chdev/vigild/internal/report"
	"github.com/s4chdev/vigild/internal/verifier"
	"github.com/s4chdev/vigild/internal/watcher"
)

// publisher receives structured incident events for the read-only
// dashboard. Nil when the dashboard is off.
type publisher interface {
	Publish(dashboard.Event)
}

type agent struct {
	publisher     publisher
	check         func() watcher.Status
	collect       func(watcher.Status) collector.Evidence
	probe         func(id string) string
	investigate   func(collector.Evidence, brain.ProbeRunner) (*brain.Investigation, error)
	reinvestigate func(collector.Evidence, brain.Prior, brain.ProbeRunner) (*brain.Investigation, error)
	execute       func(*brain.Plan) []executor.Result
	verify        func() bool
	reporter      *report.Reporter
}

func main() {
	// Subcommands that read recorded incidents and exit. They never
	// watch, diagnose, or execute anything.
	if len(os.Args) > 1 && (os.Args[1] == "stats" || os.Args[1] == "history") {
		if err := runReportCommand(os.Args[1], os.Args[2:]); err != nil {
			log.Fatalf("vigild: %v", err)
		}
		return
	}

	configPath := flag.String("config", "vigild.yaml", "path to config file")
	dryRun := flag.Bool("dry-run", false, "show fix plans without executing")
	once := flag.Bool("once", false, "check once, preview any fix plan, and exit")
	dashAddr := flag.String("dashboard", "", "serve the read-only dashboard on this loopback address, e.g. 127.0.0.1:8787 (empty: off)")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("vigild: load config: %v", err)
	}
	cfg.DryRun = cfg.DryRun || *dryRun || *once
	if err := validateNexusConfig(cfg); err != nil {
		log.Fatalf("vigild: %v", err)
	}

	b := brain.New(cfg)
	col := collector.New(cfg)
	a := agent{
		check:         watcher.New(cfg).Check,
		collect:       col.Collect,
		probe:         col.Probe,
		investigate:   b.Investigate,
		reinvestigate: b.Reinvestigate,
		execute:       executor.New(cfg).Execute,
		verify:        verifier.New(cfg).Verify,
		reporter:      report.New(cfg),
	}

	if *dashAddr != "" {
		dash := dashboard.New()
		if err := dash.Start(*dashAddr); err != nil {
			log.Fatalf("vigild: %v", err)
		}
		defer dash.Close()
		a.publisher = dash
		fmt.Printf("vigild: dashboard (read-only) at http://%s/\n", dash.Addr())
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)

	if *once {
		fmt.Printf("vigild: checking %s once (dry-run=true)\n", cfg.HealthURL)
	} else {
		fmt.Printf("vigild: watching %s every %ds (dry-run=%v)\n",
			cfg.HealthURL, cfg.PollIntervalSeconds, cfg.DryRun)
		a.publish(dashboard.Event{Type: "watching",
			Message: fmt.Sprintf("watching %s every %ds (dry-run=%v)", cfg.HealthURL, cfg.PollIntervalSeconds, cfg.DryRun)})
	}
	if err := a.run(*once, time.Duration(cfg.PollIntervalSeconds)*time.Second, stop); err != nil {
		log.Fatalf("vigild: %v", err)
	}
}

func (a agent) run(once bool, interval time.Duration, stop <-chan os.Signal) error {
	if once {
		status := a.check()
		if status.Healthy {
			fmt.Println("vigild: health check passed")
			return nil
		}
		return a.handleFailure(status, true)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastAttempt time.Time

	for {
		select {
		case <-stop:
			fmt.Println("vigild: shutting down")
			return nil
		case <-ticker.C:
			status := a.check()
			if status.Healthy {
				lastAttempt = time.Time{}
				continue
			}
			if time.Since(lastAttempt) < 60*time.Second {
				continue // cooldown: do not spam Nexus every poll
			}
			lastAttempt = time.Now()
			if err := a.handleFailure(status, false); err != nil {
				if brain.IsPermanent(err) {
					// An invalid key or missing config fails the
					// same way every cooldown. Stop loudly so the
					// operator fixes it, instead of writing an
					// incident report per retry.
					return fmt.Errorf("permanent Nexus error, stopping instead of retrying: %w", err)
				}
				log.Printf("vigild: %v", err)
			}
		}
	}
}

// handleFailure runs one full incident: collect evidence, let Nexus
// investigate (it may request extra read-only evidence probes), execute
// the approved plan, verify recovery, and, exactly once, reinvestigate
// with fresh evidence and a different fix if recovery failed.
func (a agent) handleFailure(status watcher.Status, previewOnly bool) error {
	fmt.Printf("vigild: failure detected: %s\n", status.Reason)
	a.publish(dashboard.Event{Type: "failure_detected", Reason: status.Reason})
	incident := a.reporter.Start(status)

	evidence := a.collect(status)
	incident.AddEvidence(evidence)
	a.publish(dashboard.Event{Type: "evidence_collected", Reason: status.Reason})

	inv, err := a.investigate(evidence, a.probe)
	if err != nil {
		incident.Fail(err)
		a.publish(dashboard.Event{Type: "diagnosis_failed", Message: err.Error()})
		a.saveReport(incident)
		return fmt.Errorf("diagnose: %w", err)
	}
	incident.AddInvestigation(inv)
	fmt.Printf("vigild: diagnosis: %s (confidence: %s)\n", inv.Plan.Diagnosis, inv.Plan.Confidence)
	a.publish(investigationEvent(inv, false))

	results := a.execute(inv.Plan)
	incident.AddResults(results)
	a.publish(resultsEvent(results, false))
	if previewOnly {
		a.saveReport(incident)
		return nil
	}

	if a.verify() {
		incident.Finish(true)
		fmt.Println("vigild: recovered=true")
		a.publish(recoveryEvent(true))
		a.saveReport(incident)
		return nil
	}
	a.publish(recoveryEvent(false))

	// Recovery failed: one bounded reinvestigation, never a loop.
	fmt.Println("vigild: recovery not verified; reinvestigating with fresh evidence")
	fresh := a.collect(a.check())
	prior := brain.Prior{Diagnosis: inv.Plan.Diagnosis, Actions: priorActions(incident.Results)}
	reinv, err := a.reinvestigate(fresh, prior, a.probe)
	if err != nil {
		a.publish(dashboard.Event{Type: "diagnosis_failed", Message: err.Error(), Retry: true})
		incident.Finish(false)
		a.saveReport(incident)
		return fmt.Errorf("reinvestigate: %w", err)
	}
	incident.AddReinvestigation(reinv)
	fmt.Printf("vigild: retry diagnosis: %s\n", reinv.Plan.Diagnosis)
	a.publish(investigationEvent(reinv, true))
	retryResults := a.execute(reinv.Plan)
	incident.AddRetryResults(retryResults)
	a.publish(resultsEvent(retryResults, true))

	recovered := a.verify()
	incident.Finish(recovered)
	fmt.Printf("vigild: recovered=%v\n", recovered)
	a.publish(recoveryEvent(recovered))
	a.saveReport(incident)
	return nil
}

func (a agent) saveReport(i *report.Incident) {
	path, err := a.reporter.Save(i)
	if err != nil {
		// A failed report must not hide the incident itself, but it
		// must be visible, not silently dropped. Save may still have
		// written the report (for example when only the history
		// index append failed), so print the path either way.
		log.Printf("vigild: save incident report: %v", err)
		if path == "" {
			return
		}
	}
	fmt.Printf("vigild: report=%s\n", path)
	a.publish(dashboard.Event{Type: "report_saved", Report: path})
}

// publish sends an event to the dashboard when one is running.
// The dashboard is display only; publishing can never approve or
// execute anything.
func (a agent) publish(ev dashboard.Event) {
	if a.publisher != nil {
		a.publisher.Publish(ev)
	}
}

func investigationEvent(inv *brain.Investigation, retry bool) dashboard.Event {
	ev := dashboard.Event{Type: "investigation", Retry: retry}
	if inv == nil {
		return ev
	}
	for _, r := range inv.Rounds {
		ev.Rounds = append(ev.Rounds, dashboard.Round{
			Kind:        r.Kind,
			ServedModel: r.ServedModel,
			LatencyMs:   r.Latency.Milliseconds(),
			Hypothesis:  r.Hypothesis,
			Requested:   r.Requested,
		})
	}
	if inv.Plan != nil {
		ev.Diagnosis = inv.Plan.Diagnosis
		ev.Confidence = inv.Plan.Confidence
		ev.Hypotheses = inv.Plan.Hypotheses
		ev.Commands = inv.Plan.Commands
	}
	return ev
}

func resultsEvent(results []executor.Result, retry bool) dashboard.Event {
	ev := dashboard.Event{Type: "results", Retry: retry}
	for _, r := range results {
		ev.Results = append(ev.Results, dashboard.Result{
			Command: r.Command,
			Skipped: r.Skipped,
			Err:     r.Err,
		})
	}
	return ev
}

func recoveryEvent(recovered bool) dashboard.Event {
	return dashboard.Event{Type: "recovery", Recovered: &recovered}
}

// runReportCommand implements `vigild stats` and `vigild history`:
// read-only views over the incident reports on disk.
func runReportCommand(name string, args []string) error {
	fs := flag.NewFlagSet("vigild "+name, flag.ContinueOnError)
	configPath := fs.String("config", "vigild.yaml", "path to config file (for the report dir)")
	dir := fs.String("dir", "", "report dir (overrides the config report dir)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	reportDir := *dir
	if reportDir == "" {
		if cfg, err := config.Load(*configPath); err == nil {
			reportDir = cfg.ReportDir
		} else {
			// No usable config: fall back to the default report dir
			// so stats and history still work in a bare checkout.
			reportDir = "./incidents"
		}
	}
	switch name {
	case "stats":
		stats, err := report.LoadStats(reportDir)
		if err != nil {
			return err
		}
		fmt.Print(stats.Markdown(reportDir))
	case "history":
		entries, err := report.LoadHistory(reportDir)
		if err != nil {
			return err
		}
		fmt.Print(report.FormatHistory(entries))
	}
	return nil
}

func priorActions(results []executor.Result) []brain.PriorAction {
	var actions []brain.PriorAction
	for _, r := range results {
		outcome := strings.TrimSpace(r.Output + " " + r.Err)
		if r.Skipped != "" {
			outcome = "skipped: " + r.Skipped
		}
		if len(outcome) > 300 {
			outcome = outcome[:300]
		}
		actions = append(actions, brain.PriorAction{Command: r.Command, Outcome: outcome})
	}
	return actions
}

// validateNexusConfig fails fast at startup on setup problems that
// would otherwise surface as a diagnosis failure on the first
// incident, and again on every retry after it.
func validateNexusConfig(cfg *config.Config) error {
	if cfg.NexusEndpoint == "" {
		return fmt.Errorf("nexus endpoint is not configured in the config file")
	}
	if cfg.NexusAPIKeyEnv != "" && os.Getenv(cfg.NexusAPIKeyEnv) == "" {
		return fmt.Errorf("%s is not set: export the Fireworks API key before starting vigild", cfg.NexusAPIKeyEnv)
	}
	return nil
}

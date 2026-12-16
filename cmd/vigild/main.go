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
	"github.com/s4chdev/vigild/internal/executor"
	"github.com/s4chdev/vigild/internal/report"
	"github.com/s4chdev/vigild/internal/verifier"
	"github.com/s4chdev/vigild/internal/watcher"
)

type agent struct {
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
	configPath := flag.String("config", "vigild.yaml", "path to config file")
	dryRun := flag.Bool("dry-run", false, "show fix plans without executing")
	once := flag.Bool("once", false, "check once, preview any fix plan, and exit")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("vigild: load config: %v", err)
	}
	cfg.DryRun = cfg.DryRun || *dryRun || *once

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

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)

	if *once {
		fmt.Printf("vigild: checking %s once (dry-run=true)\n", cfg.HealthURL)
	} else {
		fmt.Printf("vigild: watching %s every %ds (dry-run=%v)\n",
			cfg.HealthURL, cfg.PollIntervalSeconds, cfg.DryRun)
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
				log.Printf("vigild: %v", err)
			}
		}
	}
}

// handleFailure runs one full incident: collect evidence, let Nexus
// investigate (it may request extra read-only evidence probes), execute
// the approved plan, verify recovery, and — exactly once — reinvestigate
// with fresh evidence and a different fix if recovery failed.
func (a agent) handleFailure(status watcher.Status, previewOnly bool) error {
	fmt.Printf("vigild: failure detected: %s\n", status.Reason)
	incident := a.reporter.Start(status)

	evidence := a.collect(status)
	incident.AddEvidence(evidence)

	inv, err := a.investigate(evidence, a.probe)
	if err != nil {
		incident.Fail(err)
		a.saveReport(incident)
		return fmt.Errorf("diagnose: %w", err)
	}
	incident.AddInvestigation(inv)
	fmt.Printf("vigild: diagnosis: %s (confidence: %s)\n", inv.Plan.Diagnosis, inv.Plan.Confidence)

	incident.AddResults(a.execute(inv.Plan))
	if previewOnly {
		a.saveReport(incident)
		return nil
	}

	if a.verify() {
		incident.Finish(true)
		fmt.Println("vigild: recovered=true")
		a.saveReport(incident)
		return nil
	}

	// Recovery failed: one bounded reinvestigation, never a loop.
	fmt.Println("vigild: recovery not verified; reinvestigating with fresh evidence")
	fresh := a.collect(a.check())
	prior := brain.Prior{Diagnosis: inv.Plan.Diagnosis, Actions: priorActions(incident.Results)}
	reinv, err := a.reinvestigate(fresh, prior, a.probe)
	if err != nil {
		incident.Finish(false)
		a.saveReport(incident)
		return fmt.Errorf("reinvestigate: %w", err)
	}
	incident.AddReinvestigation(reinv)
	fmt.Printf("vigild: retry diagnosis: %s\n", reinv.Plan.Diagnosis)
	incident.AddRetryResults(a.execute(reinv.Plan))

	recovered := a.verify()
	incident.Finish(recovered)
	fmt.Printf("vigild: recovered=%v\n", recovered)
	a.saveReport(incident)
	return nil
}

func (a agent) saveReport(i *report.Incident) {
	path, err := a.reporter.Save(i)
	if err != nil {
		// A failed report must not hide the incident itself, but it
		// must be visible, not silently dropped.
		log.Printf("vigild: save incident report: %v", err)
		return
	}
	fmt.Printf("vigild: report=%s\n", path)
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

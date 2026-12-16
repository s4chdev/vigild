// Command vigild watches a service, diagnoses failure with Nexus,
// proposes a fix, executes it with approval, and verifies recovery.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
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
	check    func() watcher.Status
	collect  func(watcher.Status) collector.Evidence
	diagnose func(collector.Evidence) (*brain.Plan, error)
	execute  func(*brain.Plan) []executor.Result
	verify   func() bool
	reporter *report.Reporter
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

	a := agent{
		check:    watcher.New(cfg).Check,
		collect:  collector.New(cfg).Collect,
		diagnose: brain.New(cfg).Diagnose,
		execute:  executor.New(cfg).Execute,
		verify:   verifier.New(cfg).Verify,
		reporter: report.New(cfg),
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

func (a agent) handleFailure(status watcher.Status, previewOnly bool) error {
	fmt.Printf("vigild: failure detected: %s\n", status.Reason)
	incident := a.reporter.Start(status)

	evidence := a.collect(status)
	incident.AddEvidence(evidence)

	plan, err := a.diagnose(evidence)
	if err != nil {
		incident.Fail(err)
		a.reporter.Save(incident)
		return fmt.Errorf("diagnose: %w", err)
	}
	incident.AddPlan(plan)
	fmt.Printf("vigild: diagnosis: %s\n", plan.Diagnosis)

	incident.AddResults(a.execute(plan))
	if previewOnly {
		path := a.reporter.Save(incident)
		fmt.Printf("vigild: plan preview report=%s\n", path)
		return nil
	}

	recovered := a.verify()
	incident.Finish(recovered)
	path := a.reporter.Save(incident)
	fmt.Printf("vigild: recovered=%v report=%s\n", recovered, path)
	return nil
}

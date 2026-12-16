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

func main() {
	configPath := flag.String("config", "vigild.yaml", "path to config file")
	dryRun := flag.Bool("dry-run", false, "show fix plans without executing")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("vigild: load config: %v", err)
	}
	if *dryRun {
		cfg.DryRun = true
	}

	w := watcher.New(cfg)
	c := collector.New(cfg)
	b := brain.New(cfg)
	e := executor.New(cfg)
	v := verifier.New(cfg)
	r := report.New(cfg)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	fmt.Printf("vigild: watching %s every %ds (dry-run=%v)\n",
		cfg.HealthURL, cfg.PollIntervalSeconds, cfg.DryRun)

	ticker := time.NewTicker(time.Duration(cfg.PollIntervalSeconds) * time.Second)
	defer ticker.Stop()
	var lastAttempt time.Time

	for {
		select {
		case <-stop:
			fmt.Println("vigild: shutting down")
			return
		case <-ticker.C:
			status := w.Check()
			if status.Healthy {
				lastAttempt = time.Time{}
				continue
			}
			if time.Since(lastAttempt) < 60*time.Second {
				continue // cooldown: do not spam Nexus every poll
			}
			lastAttempt = time.Now()
			fmt.Printf("vigild: failure detected: %s\n", status.Reason)
			incident := r.Start(status)

			evidence := c.Collect(status)
			incident.AddEvidence(evidence)

			plan, err := b.Diagnose(evidence)
			if err != nil {
				log.Printf("vigild: diagnose: %v", err)
				incident.Fail(err)
				r.Save(incident)
				continue
			}
			incident.AddPlan(plan)
			fmt.Printf("vigild: diagnosis: %s\n", plan.Diagnosis)

			results := e.Execute(plan)
			incident.AddResults(results)

			recovered := v.Verify()
			incident.Finish(recovered)
			path := r.Save(incident)
			fmt.Printf("vigild: recovered=%v report=%s\n", recovered, path)
		}
	}
}

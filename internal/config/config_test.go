package config

import (
	"strings"
	"testing"
)

func TestLoadExample(t *testing.T) {
	cfg, err := Load("../../examples/vigild.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(cfg.Targets))
	}
	if cfg.Targets[0].Container != "vigild-demo-app" {
		t.Fatalf("container = %q", cfg.Targets[0].Container)
	}
	if cfg.Targets[1].BackupPath == "" {
		t.Fatal("nginx backup_path not parsed")
	}
	if len(cfg.Allowlist) != 5 {
		t.Fatalf("allowlist = %d, want 5", len(cfg.Allowlist))
	}
	if cfg.Targets[1].Kind != "docker-nginx" || cfg.Targets[1].Container != "vigild-demo-app" {
		t.Fatalf("nginx target must stay inside demo container: %+v", cfg.Targets[1])
	}
	// The demo allowlist must never reach host Nginx or systemd on a
	// shared VPS. Every entry names the demo container.
	for _, cmd := range cfg.Allowlist {
		if !strings.Contains(cmd, "vigild-demo-app") {
			t.Fatalf("allowlist entry does not name demo container: %q", cmd)
		}
		if strings.Contains(cmd, "systemctl") {
			t.Fatalf("allowlist entry touches host systemd: %q", cmd)
		}
	}
	if !cfg.RequireApproval || !cfg.DryRun {
		t.Fatal("approval/dry-run defaults lost")
	}
	if cfg.HealthURL != "http://127.0.0.1:18080/" {
		t.Fatalf("health_url = %q", cfg.HealthURL)
	}
}

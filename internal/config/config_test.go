package config

import "testing"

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
	if !cfg.RequireApproval || !cfg.DryRun {
		t.Fatal("approval/dry-run defaults lost")
	}
	if cfg.HealthURL != "http://localhost:8080/health" {
		t.Fatalf("health_url = %q", cfg.HealthURL)
	}
}

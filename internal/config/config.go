package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config is vigild's runtime configuration.
type Config struct {
	PollIntervalSeconds int
	HealthURL           string
	DryRun              bool
	Targets             []Target
	NexusEndpoint       string
	NexusModel          string
	NexusAPIKeyEnv      string
	RequireApproval     bool
	Allowlist           []string
	ReportDir           string
}

type Target struct {
	Name       string `yaml:"name"`
	Kind       string `yaml:"kind"` // docker | systemd | nginx
	Container  string `yaml:"container"`
	Service    string `yaml:"service"`
	ConfigPath string `yaml:"config_path"`
	BackupPath string `yaml:"backup_path"`
}

// fileConfig mirrors the YAML layout in examples/vigild.example.yaml.
type fileConfig struct {
	PollIntervalSeconds int      `yaml:"poll_interval_seconds"`
	HealthURL           string   `yaml:"health_url"`
	DryRun              bool     `yaml:"dry_run"`
	Targets             []Target `yaml:"targets"`
	Nexus               struct {
		Endpoint  string `yaml:"endpoint"`
		Model     string `yaml:"model"`
		APIKeyEnv string `yaml:"api_key_env"`
	} `yaml:"nexus"`
	Executor struct {
		RequireApproval *bool    `yaml:"require_approval"`
		Allowlist       []string `yaml:"allowlist"`
	} `yaml:"executor"`
	Report struct {
		Dir string `yaml:"dir"`
	} `yaml:"report"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fc fileConfig
	if err := yaml.Unmarshal(data, &fc); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg := &Config{
		PollIntervalSeconds: 5,
		HealthURL:           "http://localhost:8080/health",
		NexusModel:          "nexus-auto",
		NexusAPIKeyEnv:      "FIREWORKS_API_KEY",
		RequireApproval:     true,
		ReportDir:           "./incidents",
		Targets:             fc.Targets,
		Allowlist:           fc.Executor.Allowlist,
		DryRun:              fc.DryRun,
		NexusEndpoint:       fc.Nexus.Endpoint,
	}
	if fc.PollIntervalSeconds > 0 {
		cfg.PollIntervalSeconds = fc.PollIntervalSeconds
	}
	if fc.HealthURL != "" {
		cfg.HealthURL = fc.HealthURL
	}
	if fc.Nexus.Model != "" {
		cfg.NexusModel = fc.Nexus.Model
	}
	if fc.Nexus.APIKeyEnv != "" {
		cfg.NexusAPIKeyEnv = fc.Nexus.APIKeyEnv
	}
	if fc.Executor.RequireApproval != nil {
		cfg.RequireApproval = *fc.Executor.RequireApproval
	}
	if fc.Report.Dir != "" {
		cfg.ReportDir = fc.Report.Dir
	}
	if cfg.HealthURL == "" {
		return nil, fmt.Errorf("health_url is required")
	}
	return cfg, nil
}

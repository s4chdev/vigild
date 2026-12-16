package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is vigild's runtime configuration.
// TODO: replace the tiny parser with a real YAML library once dependencies land.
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
	Name       string
	Kind       string // docker | systemd | nginx
	Container  string
	Service    string
	ConfigPath string
	BackupPath string
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := &Config{
		PollIntervalSeconds: 5,
		HealthURL:           "http://localhost:8080/health",
		NexusModel:          "nexus-auto",
		NexusAPIKeyEnv:      "FIREWORKS_API_KEY",
		RequireApproval:     true,
		ReportDir:           "./incidents",
	}
	// Minimal key: value scan for top-level scalars. Targets and allowlist
	// parsing lands with the YAML dependency.
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key {
		case "poll_interval_seconds":
			if n, err := strconv.Atoi(value); err == nil {
				cfg.PollIntervalSeconds = n
			}
		case "health_url":
			cfg.HealthURL = value
		case "dry_run":
			cfg.DryRun = value == "true"
		case "endpoint":
			cfg.NexusEndpoint = value
		case "model":
			cfg.NexusModel = value
		case "api_key_env":
			cfg.NexusAPIKeyEnv = value
		case "require_approval":
			cfg.RequireApproval = value == "true"
		case "dir":
			cfg.ReportDir = value
		}
	}
	if cfg.HealthURL == "" {
		return nil, fmt.Errorf("health_url is required")
	}
	return cfg, nil
}

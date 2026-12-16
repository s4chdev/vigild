package brain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/s4chdev/vigild/internal/collector"
	"github.com/s4chdev/vigild/internal/config"
)

// Plan is the structured diagnosis and fix plan returned by Nexus.
type Plan struct {
	Diagnosis   string   `json:"diagnosis"`
	Confidence  string   `json:"confidence"`
	Commands    []string `json:"commands"`
	Risks       []string `json:"risks"`
	Postmortem  string   `json:"postmortem"`
	ServedModel string   `json:"-"`
}

type Brain struct {
	cfg    *config.Config
	client *http.Client
}

func New(cfg *config.Config) *Brain {
	return &Brain{cfg: cfg, client: &http.Client{Timeout: 60 * time.Second}}
}

const systemPrompt = `You are vigild, a self-healing VPS agent. Given failure evidence, respond with JSON only:
{"diagnosis":"...","confidence":"high|medium|low","commands":["..."],"risks":["..."],"postmortem":"..."}
Hard rules:
- commands must be copied EXACTLY from the allowlist provided. No other commands.
- No investigative commands (no ss, journalctl, systemctl status, curl). Evidence is already collected.
- No placeholders like <unit-name>. Use the exact target names provided.
- Prefer the smallest fix: start or restart the failed target, or restore its config backup.
- If the failure is an nginx config test failure, restore the config backup first, then test the config, then reload, in that order, using only allowlisted commands.
- One risk string per command, same order.`

// Diagnose sends evidence to Nexus (open weights via Nexus Auto) and parses the plan.
func (b *Brain) Diagnose(ev collector.Evidence) (*Plan, error) {
	if b.cfg.NexusEndpoint == "" {
		return nil, fmt.Errorf("nexus endpoint not configured")
	}
	var targets []string
	for _, tg := range b.cfg.Targets {
		targets = append(targets, fmt.Sprintf("%s kind=%s container=%s service=%s config=%s backup=%s", tg.Name, tg.Kind, tg.Container, tg.Service, tg.ConfigPath, tg.BackupPath))
	}
	prompt := fmt.Sprintf("Failure: %s\nTargets: %s\nAllowlist (commands must match exactly): %s\nService: %s\nExit state: %s\nLogs:\n%s",
		ev.Reason, strings.Join(targets, "; "), strings.Join(b.cfg.Allowlist, " | "), ev.Service, ev.ExitState, truncate(ev.Logs, 8000))

	body, _ := json.Marshal(map[string]any{
		"model": b.cfg.NexusModel,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": prompt},
		},
		"response_format": map[string]string{"type": "json_object"},
	})
	req, err := http.NewRequest(http.MethodPost, b.cfg.NexusEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := os.Getenv(b.cfg.NexusAPIKeyEnv); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nexus returned %d: %s", resp.StatusCode, truncate(string(data), 500))
	}
	return parsePlan(data)
}

func parsePlan(data []byte) (*Plan, error) {
	var chat struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &chat); err != nil {
		return nil, err
	}
	if len(chat.Choices) == 0 {
		return nil, fmt.Errorf("nexus returned no choices")
	}
	var plan Plan
	if err := json.Unmarshal([]byte(chat.Choices[0].Message.Content), &plan); err != nil {
		return nil, fmt.Errorf("parse plan: %w", err)
	}
	plan.ServedModel = chat.Model
	return &plan, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

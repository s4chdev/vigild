package brain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/s4chdev/vigild/internal/collector"
	"github.com/s4chdev/vigild/internal/config"
	"github.com/s4chdev/vigild/internal/redact"
)

// HTTPError is a non-200 response from Nexus.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("nexus returned %d: %s", e.StatusCode, e.Body)
}

// ErrNotConfigured marks a Nexus setup problem that retrying cannot
// fix: no endpoint, or the API key env var is unset.
var ErrNotConfigured = errors.New("nexus not configured")

// IsPermanent reports whether err will keep failing until the
// operator fixes configuration and restarts. Auth failures are the
// case that matters: a watcher retrying an invalid key every
// cooldown writes an incident report each time and heals nothing.
func IsPermanent(err error) bool {
	if errors.Is(err, ErrNotConfigured) {
		return true
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode == http.StatusUnauthorized ||
			httpErr.StatusCode == http.StatusForbidden
	}
	return false
}

// Plan is the structured diagnosis and fix plan returned by Nexus.
type Plan struct {
	Diagnosis   string   `json:"diagnosis"`
	Confidence  string   `json:"confidence"`
	Hypotheses  []string `json:"hypotheses"` // candidate root causes, ranked
	Commands    []string `json:"commands"`
	Risks       []string `json:"risks"`
	Postmortem  string   `json:"postmortem"`
	ServedModel string   `json:"-"`
}

// Round records one Nexus call during an investigation.
type Round struct {
	Kind        string        // "plan" (final plan) or "evidence" (probe request)
	ServedModel string        // the model Nexus actually served for this call
	Latency     time.Duration // request to response
	// For evidence rounds only: the working hypothesis and the probes
	// the model asked for.
	Hypothesis string
	Requested  []string
}

// Investigation is the outcome of one diagnose loop: the final plan and
// one Round per Nexus call it took to get there.
type Investigation struct {
	Plan   *Plan
	Rounds []Round
}

// PriorAction is one step of a remediation attempt that already ran.
type PriorAction struct {
	Command string
	Outcome string
}

// Prior describes an earlier, failed remediation attempt so the
// reinvestigation does not repeat it.
type Prior struct {
	Diagnosis string
	Actions   []PriorAction
}

// ProbeRunner runs a read-only evidence probe by id.
type ProbeRunner func(id string) string

type Brain struct {
	cfg    *config.Config
	client *http.Client
}

func New(cfg *config.Config) *Brain {
	return &Brain{cfg: cfg, client: &http.Client{Timeout: 60 * time.Second}}
}

// maxEvidenceRounds caps how often the model may ask for more evidence
// before it must produce a plan. The cap keeps an incident a handful of
// fast calls instead of an unbounded conversation.
const maxEvidenceRounds = 2

const systemPrompt = `You are vigild, a self-healing VPS agent, running an incident investigation. Respond with JSON only.

Two response shapes:

1. Evidence request, ONLY if the evidence so far cannot identify the fix:
{"need_evidence":["<probe id>",...],"working_hypothesis":"what you suspect, and why this probe confirms or rules it out"}
Use probe ids exactly as listed in "Available evidence probes". You have at most 2 evidence requests before you must produce a plan.

2. Final plan:
{"diagnosis":"...","confidence":"high|medium|low","hypotheses":["most likely root cause","second candidate",...],"commands":[...],"risks":[...],"postmortem":"..."}

Hard rules:
- Work like an investigator: consider the plausible root causes, rank them in "hypotheses", and make the diagnosis and fix address the top one.
- commands must be copied EXACTLY from the allowlist provided. No other commands.
- No placeholders like <unit-name>. Use the exact target names provided.
- Prefer the smallest fix: start or restart the failed target, or restore its config backup.
- If the failure is an nginx config test failure, restore the config backup first, then test the config, then reload, in that order, using only allowlisted commands. The executor aborts the whole plan if any step fails, so the order matters.
- One risk string per command, same order.
- If no allowlisted command can fix the failure, return an empty commands list and say so in the diagnosis.`

// Investigate runs the iterative diagnosis loop against Nexus: an
// initial read of the evidence, then up to maxEvidenceRounds rounds in
// which the model may request additional read-only probes before it
// must return a final plan.
func (b *Brain) Investigate(ev collector.Evidence, probe ProbeRunner) (*Investigation, error) {
	return b.investigate(ev, "", maxEvidenceRounds, probe)
}

// Reinvestigate diagnoses again after a remediation attempt failed to
// recover the service. The prior attempt is included so the model does
// not repeat it, and only one evidence round is allowed to keep the
// retry fast.
func (b *Brain) Reinvestigate(ev collector.Evidence, prior Prior, probe ProbeRunner) (*Investigation, error) {
	var followup strings.Builder
	followup.WriteString("A remediation was already attempted and FAILED to recover the service. Do not repeat the same fix.\n")
	fmt.Fprintf(&followup, "Previous diagnosis: %s\n", prior.Diagnosis)
	followup.WriteString("Previous actions and their outcomes:\n")
	for _, a := range prior.Actions {
		outcome, _ := redact.Logs(a.Outcome)
		fmt.Fprintf(&followup, "- `%s` -> %s\n", a.Command, strings.TrimSpace(outcome))
	}
	followup.WriteString("\nDiagnose again from the fresh evidence below, and prefer a different fix.\n\n")
	return b.investigate(ev, followup.String(), 1, probe)
}

func (b *Brain) investigate(ev collector.Evidence, followup string, maxEvidence int, probe ProbeRunner) (*Investigation, error) {
	if b.cfg.NexusEndpoint == "" {
		return nil, fmt.Errorf("%w: endpoint is empty", ErrNotConfigured)
	}
	var targets []string
	for _, tg := range b.cfg.Targets {
		targets = append(targets, fmt.Sprintf("%s kind=%s container=%s service=%s config=%s backup=%s", tg.Name, tg.Kind, tg.Container, tg.Service, tg.ConfigPath, tg.BackupPath))
	}
	var probeList []string
	probes := collector.Probes(b.cfg)
	valid := map[string]bool{}
	for _, p := range probes {
		valid[p.ID] = true
		probeList = append(probeList, p.ID+" ("+p.Description+")")
	}

	logs, redactions := redact.Logs(ev.Logs)
	if redactions > 0 {
		fmt.Printf("vigild: redacted %d potential secrets from evidence before sending to Nexus\n", redactions)
	}

	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Failure: %s\n", ev.Reason)
	prompt.WriteString(followup)
	fmt.Fprintf(&prompt, "Targets: %s\n", strings.Join(targets, "; "))
	fmt.Fprintf(&prompt, "Allowlist (commands must match exactly): %s\n", strings.Join(b.cfg.Allowlist, " | "))
	fmt.Fprintf(&prompt, "Available evidence probes (request by exact id): %s\n", strings.Join(probeList, "; "))
	fmt.Fprintf(&prompt, "Service: %s\nExit state: %s\nLogs:\n%s\n", ev.Service, ev.ExitState, truncate(logs, 8000))

	messages := []map[string]string{
		{"role": "system", "content": systemPrompt},
		{"role": "user", "content": prompt.String()},
	}

	inv := &Investigation{}
	for round := 0; ; round++ {
		model, content, latency, err := b.call(messages)
		if err != nil {
			return nil, err
		}
		turn, err := parseTurn(content)
		if err != nil {
			return nil, err
		}
		if len(turn.NeedEvidence) == 0 {
			turn.Plan.ServedModel = model
			inv.Plan = &turn.Plan
			inv.Rounds = append(inv.Rounds, Round{Kind: "plan", ServedModel: model, Latency: latency})
			return inv, nil
		}
		if round >= maxEvidence {
			return nil, fmt.Errorf("nexus kept requesting evidence after %d rounds without producing a plan", maxEvidence)
		}
		inv.Rounds = append(inv.Rounds, Round{
			Kind:        "evidence",
			ServedModel: model,
			Latency:     latency,
			Hypothesis:  turn.WorkingHypothesis,
			Requested:   turn.NeedEvidence,
		})
		var findings strings.Builder
		fmt.Fprintf(&findings, "Additional evidence (round %d of %d):\n", round+1, maxEvidence)
		for _, id := range turn.NeedEvidence {
			if !valid[id] {
				fmt.Fprintf(&findings, "--- probe %s: not available; request one of the listed probe ids ---\n", id)
				continue
			}
			out, _ := redact.Logs(probe(id))
			fmt.Fprintf(&findings, "--- probe %s ---\n%s\n", id, strings.TrimSpace(out))
		}
		messages = append(messages,
			map[string]string{"role": "assistant", "content": content},
			map[string]string{"role": "user", "content": findings.String()},
		)
	}
}

// call makes one chat completions request and returns the model that
// served it, the message content, and the request latency.
func (b *Brain) call(messages []map[string]string) (string, string, time.Duration, error) {
	body, err := json.Marshal(map[string]any{
		"model":           b.cfg.NexusModel,
		"messages":        messages,
		"response_format": map[string]string{"type": "json_object"},
	})
	if err != nil {
		return "", "", 0, err
	}
	req, err := http.NewRequest(http.MethodPost, b.cfg.NexusEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	key := ""
	if b.cfg.NexusAPIKeyEnv != "" {
		key = os.Getenv(b.cfg.NexusAPIKeyEnv)
		if key == "" {
			return "", "", 0, fmt.Errorf("%w: %s is not set", ErrNotConfigured, b.cfg.NexusAPIKeyEnv)
		}
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	start := time.Now()
	resp, err := b.client.Do(req)
	latency := time.Since(start)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", 0, &HTTPError{StatusCode: resp.StatusCode, Body: truncate(string(data), 500)}
	}
	return parseChat(data, latency)
}

func parseChat(data []byte, latency time.Duration) (string, string, time.Duration, error) {
	var chat struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &chat); err != nil {
		return "", "", 0, err
	}
	if len(chat.Choices) == 0 {
		return "", "", 0, fmt.Errorf("nexus returned no choices")
	}
	return chat.Model, chat.Choices[0].Message.Content, latency, nil
}

// investigationTurn is either an evidence request or a final plan; a
// non-empty need_evidence means the model is not ready to plan yet.
type investigationTurn struct {
	NeedEvidence      []string `json:"need_evidence"`
	WorkingHypothesis string   `json:"working_hypothesis"`
	Plan
}

func parseTurn(content string) (*investigationTurn, error) {
	var turn investigationTurn
	if err := json.Unmarshal([]byte(content), &turn); err != nil {
		return nil, fmt.Errorf("parse plan: %w", err)
	}
	return &turn, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

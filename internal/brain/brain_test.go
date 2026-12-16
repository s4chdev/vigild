package brain

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/s4chdev/vigild/internal/collector"
	"github.com/s4chdev/vigild/internal/config"
)

const planContent = `{"diagnosis":"Demo stopped","confidence":"high","hypotheses":["container was stopped","host rebooted"],"commands":["docker start vigild-demo-app"],"risks":["low"],"postmortem":"Document stop"}`

func chatResponse(model, content string) string {
	body, _ := json.Marshal(map[string]any{
		"model": model,
		"choices": []map[string]any{{
			"message": map[string]string{"role": "assistant", "content": content},
		}},
	})
	return string(body)
}

func testConfig(endpoint string) *config.Config {
	return &config.Config{
		NexusEndpoint: endpoint,
		NexusModel:    "auto",
		Allowlist:     []string{"docker start vigild-demo-app"},
		Targets: []config.Target{{
			Name: "app", Kind: "docker", Container: "vigild-demo-app",
		}},
	}
}

func TestParseTurnReadsPlanAndEvidenceRequest(t *testing.T) {
	plan, err := parseTurn(planContent)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Diagnosis != "Demo stopped" || len(plan.Commands) != 1 ||
		plan.Commands[0] != "docker start vigild-demo-app" {
		t.Errorf("plan = %+v, want the demo start plan", plan.Plan)
	}
	if len(plan.Hypotheses) != 2 {
		t.Errorf("hypotheses = %q, want 2 ranked causes", plan.Hypotheses)
	}

	req, err := parseTurn(`{"need_evidence":["memory_usage"],"working_hypothesis":"OOM kill"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.NeedEvidence) != 1 || req.NeedEvidence[0] != "memory_usage" {
		t.Errorf("need_evidence = %q, want [memory_usage]", req.NeedEvidence)
	}
	if req.WorkingHypothesis != "OOM kill" {
		t.Errorf("working_hypothesis = %q", req.WorkingHypothesis)
	}
}

func TestInvestigateRequestsEvidenceThenPlans(t *testing.T) {
	var calls int32
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		switch atomic.AddInt32(&calls, 1) {
		case 1:
			io.WriteString(w, chatResponse("model-a", `{"need_evidence":["memory_usage","bogus_probe"],"working_hypothesis":"OOM kill suspected"}`))
		case 2:
			io.WriteString(w, chatResponse("model-b", planContent))
		default:
			t.Errorf("unexpected call %d", calls)
		}
	}))
	defer server.Close()

	var probed []string
	inv, err := New(testConfig(server.URL)).Investigate(
		collector.Evidence{Reason: "demo is down", Logs: "worker exited"},
		func(id string) string {
			probed = append(probed, id)
			return "Mem: 100 99 1"
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if inv.Plan == nil || inv.Plan.Diagnosis != "Demo stopped" {
		t.Fatalf("plan = %+v, want the final plan", inv.Plan)
	}
	if inv.Plan.ServedModel != "model-b" {
		t.Errorf("served model = %q, want model-b", inv.Plan.ServedModel)
	}
	if len(probed) != 1 || probed[0] != "memory_usage" {
		t.Errorf("probes run = %q, want only memory_usage", probed)
	}
	if len(inv.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(inv.Rounds))
	}
	if inv.Rounds[0].Kind != "evidence" || inv.Rounds[0].ServedModel != "model-a" {
		t.Errorf("round 0 = %+v, want an evidence round from model-a", inv.Rounds[0])
	}
	if inv.Rounds[0].Hypothesis != "OOM kill suspected" {
		t.Errorf("round 0 hypothesis = %q", inv.Rounds[0].Hypothesis)
	}
	if inv.Rounds[1].Kind != "plan" || inv.Rounds[1].ServedModel != "model-b" {
		t.Errorf("round 1 = %+v, want the plan round from model-b", inv.Rounds[1])
	}
	if inv.Rounds[0].Latency < 0 || inv.Rounds[1].Latency < 0 {
		t.Errorf("latencies not recorded: %+v", inv.Rounds)
	}

	// The second request must carry the probe result, reject the
	// unknown probe id, and keep the conversation history.
	second := bodies[1]
	for _, want := range []string{
		`"role":"assistant"`,
		"Mem: 100 99 1",
		"bogus_probe: not available",
	} {
		if !strings.Contains(second, want) {
			t.Errorf("second Nexus request missing %q:\n%s", want, second)
		}
	}
}

func TestInvestigatePlansImmediatelyWithoutEvidenceRequest(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) != 1 {
			t.Errorf("calls = %d, want 1", calls)
		}
		io.WriteString(w, chatResponse("model-a", planContent))
	}))
	defer server.Close()

	inv, err := New(testConfig(server.URL)).Investigate(
		collector.Evidence{Reason: "demo is down"}, func(string) string {
			t.Fatal("probe must not run when no evidence is requested")
			return ""
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Rounds) != 1 || inv.Rounds[0].Kind != "plan" {
		t.Fatalf("rounds = %+v, want a single plan round", inv.Rounds)
	}
}

func TestInvestigateStopsWhenModelNeverPlans(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, chatResponse("model-a", `{"need_evidence":["memory_usage"],"working_hypothesis":"still unsure"}`))
	}))
	defer server.Close()

	_, err := New(testConfig(server.URL)).Investigate(
		collector.Evidence{Reason: "demo is down"}, func(string) string { return "Mem: 100 99 1" })
	if err == nil || !strings.Contains(err.Error(), "without producing a plan") {
		t.Fatalf("Investigate() err = %v, want the evidence-round cap error", err)
	}
}

func TestInvestigateRedactsSecretsInEveryOutboundMessage(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		switch len(bodies) {
		case 1:
			io.WriteString(w, chatResponse("model-a", `{"need_evidence":["memory_usage"],"working_hypothesis":"h"}`))
		default:
			io.WriteString(w, chatResponse("model-b", planContent))
		}
	}))
	defer server.Close()

	_, err := New(testConfig(server.URL)).Investigate(
		collector.Evidence{
			Reason: "demo is down",
			Logs:   "FIREWORKS_API_KEY=fw_secretsecretsecret12 crashed",
		},
		func(id string) string { return "password=hunter2" },
	)
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range bodies {
		if strings.Contains(body, "fw_secretsecretsecret12") || strings.Contains(body, "hunter2") {
			t.Errorf("request %d leaked a secret:\n%s", i+1, body)
		}
		if !strings.Contains(body, "[REDACTED]") {
			t.Errorf("request %d has no redaction marker:\n%s", i+1, body)
		}
	}
}

func TestReinvestigateIncludesPriorAttempt(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		io.WriteString(w, chatResponse("model-b", planContent))
	}))
	defer server.Close()

	_, err := New(testConfig(server.URL)).Reinvestigate(
		collector.Evidence{Reason: "still down"},
		Prior{
			Diagnosis: "container stopped",
			Actions:   []PriorAction{{Command: "docker start vigild-demo-app", Outcome: "exit 1"}},
		},
		func(string) string { return "" },
	)
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &request); err != nil {
		t.Fatal(err)
	}
	first := ""
	for _, m := range request.Messages {
		if m.Role == "user" {
			first = m.Content
		}
	}
	for _, want := range []string{
		"FAILED to recover",
		"Do not repeat the same fix",
		"Previous diagnosis: container stopped",
		"- `docker start vigild-demo-app` -> exit 1",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("reinvestigation prompt missing %q:\n%s", want, first)
		}
	}
}

func TestPermanentErrors(t *testing.T) {
	for _, tc := range []struct {
		status    int
		permanent bool
	}{
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusInternalServerError, false},
		{http.StatusTooManyRequests, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"error":"nope"}`))
		}))
		b := New(testConfig(server.URL))
		_, err := b.Investigate(collector.Evidence{Reason: "down"}, func(string) string { return "" })
		server.Close()
		if err == nil {
			t.Fatalf("status %d: error = nil", tc.status)
		}
		if got := IsPermanent(err); got != tc.permanent {
			t.Errorf("status %d: IsPermanent = %v, want %v (err: %v)", tc.status, got, tc.permanent, err)
		}
		if tc.status == http.StatusUnauthorized && !strings.Contains(err.Error(), "nexus returned 401") {
			t.Errorf("401 error text changed: %v", err)
		}
	}
}

func TestMissingAPIKeyIsPermanent(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:1/unreachable")
	cfg.NexusAPIKeyEnv = "VIGILD_TEST_KEY_THAT_IS_UNSET"
	b := New(cfg)
	_, err := b.Investigate(collector.Evidence{Reason: "down"}, func(string) string { return "" })
	if !IsPermanent(err) {
		t.Errorf("missing key error = %v, want permanent", err)
	}
}

package brain

import "testing"

func TestParsePlanUsesServedModelFromResponse(t *testing.T) {
	const response = `{
		"model": "accounts/fireworks/models/example",
		"choices": [{
			"message": {
				"content": "{\"diagnosis\":\"Demo stopped\",\"commands\":[\"docker start vigild-demo-app\"],\"served_model\":\"auto\"}"
			}
		}]
	}`
	plan, err := parsePlan([]byte(response))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := plan.ServedModel, "accounts/fireworks/models/example"; got != want {
		t.Errorf("ServedModel = %q, want %q", got, want)
	}
	if len(plan.Commands) != 1 || plan.Commands[0] != "docker start vigild-demo-app" {
		t.Errorf("Commands = %q, want the exact demo start command", plan.Commands)
	}
}

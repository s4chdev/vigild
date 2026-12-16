package redact

import (
	"strings"
	"testing"
)

func TestLogsRedactsCommonSecretShapes(t *testing.T) {
	for _, tt := range []struct {
		name  string
		in    string
		want  string
		count int
	}{
		{name: "fireworks key", in: "FIREWORKS_API_KEY=fw_abc123def456ghi789", want: "FIREWORKS_API_KEY=[REDACTED]", count: 1},
		{name: "bearer header", in: "Authorization: Bearer eyJhbGciOi.abc.def123", want: "Authorization: Bearer [REDACTED]", count: 1},
		{name: "jwt in logs", in: `token was "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4f"`, count: 1},
		{name: "openai style key", in: "using key sk-proj-abcdefgh12345678", want: "using key [REDACTED]", count: 1},
		{name: "password in url", in: "connect postgres://vigild:hunter2@db.internal:5432/app", want: "connect postgres://vigild:[REDACTED]@db.internal:5432/app", count: 1},
		{name: "password assignment", in: "password: supersecret123", want: "password:[REDACTED]", count: 1},
		{name: "aws access key", in: "aws key AKIAIOSFODNN7EXAMPLE leaked", want: "aws key [REDACTED] leaked", count: 1},
		{name: "github token", in: "curl -H ghp_16CXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX", want: "curl -H [REDACTED]", count: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, n := Logs(tt.in)
			if tt.want != "" && got != tt.want {
				t.Errorf("Logs(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if tt.count != 0 && n != tt.count {
				t.Errorf("Logs(%q) count = %d, want %d", tt.in, n, tt.count)
			}
			if strings.Contains(got, "REDACTED") == false {
				t.Errorf("Logs(%q) = %q, want a redaction", tt.in, got)
			}
		})
	}
}

func TestLogsLeavesOrdinaryLogsAlone(t *testing.T) {
	in := `2026-12-16 worker exited
nginx: [emerg] unknown directive "brrr" in /etc/nginx/conf.d/default.conf:12
container vigild-demo-app exited exit=137`
	got, n := Logs(in)
	if got != in {
		t.Errorf("Logs() changed an ordinary log:\ngot  %q\nwant %q", got, in)
	}
	if n != 0 {
		t.Errorf("Logs() count = %d, want 0", n)
	}
}

func TestLogsRedactsMultipleOccurrences(t *testing.T) {
	in := "key=alpha123456789 key=beta123456789"
	got, n := Logs(in)
	if want := "key=[REDACTED] key=[REDACTED]"; got != want {
		t.Errorf("Logs() = %q, want %q", got, want)
	}
	if n != 2 {
		t.Errorf("count = %d, want 2", n)
	}
}

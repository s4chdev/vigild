package dashboard

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateAddrLoopbackOnly(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8787", "127.0.0.1:0", "[::1]:8787", "localhost:8787"} {
		if err := ValidateAddr(addr); err != nil {
			t.Errorf("ValidateAddr(%q) = %v, want nil", addr, err)
		}
	}
	for _, addr := range []string{
		"0.0.0.0:8787", ":8787", "192.168.1.10:8787", "[::]:8787",
		"example.com:8787", "127.0.0.1:notaport", "127.0.0.1:99999", "127.0.0.1",
	} {
		if err := ValidateAddr(addr); err == nil {
			t.Errorf("ValidateAddr(%q) = nil, want loopback rejection", addr)
		}
	}
}

func TestStartRejectsNonLoopback(t *testing.T) {
	if err := New().Start("0.0.0.0:0"); err == nil {
		t.Fatal("Start(0.0.0.0:0) = nil, want rejection before listening")
	}
}

func TestReadOnlyMethods(t *testing.T) {
	s := New()
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		for _, path := range []string{"/", "/events", "/approve"} {
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader("y")))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s = %d, want 405", method, path, rec.Code)
			}
		}
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/approve", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /approve = %d, want 404 (no such endpoint)", rec.Code)
	}
}

func TestPageServesEmbeddedHTML(t *testing.T) {
	rec := httptest.NewRecorder()
	New().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"vigild", "EventSource", "/events", "read-only"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		t.Error("page references external assets, want fully embedded")
	}
}

func TestEventsStreamReplaysAndStreams(t *testing.T) {
	s := New()
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	recovered := true
	s.Publish(Event{Type: "failure_detected", Reason: "demo is down"})

	resp, err := http.Get("http://" + s.Addr() + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /events = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if line := sc.Text(); strings.HasPrefix(line, "data: ") {
				lines <- line
			}
		}
	}()
	// First line is the replayed history event.
	select {
	case line := <-lines:
		if !strings.Contains(line, `"failure_detected"`) {
			t.Errorf("replayed event = %s, want failure_detected", line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no replayed event within 2s")
	}
	// Then live events stream as they are published.
	s.Publish(Event{Type: "recovery", Recovered: &recovered})
	select {
	case line := <-lines:
		if !strings.Contains(line, `"recovery"`) || !strings.Contains(line, `"recovered":true`) {
			t.Errorf("live event = %s, want recovery recovered=true", line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no live event within 2s")
	}
}

// Package dashboard serves a read-only, loopback-only view of vigild
// incidents. It can display events and nothing else: there is no
// endpoint that executes, approves, or mutates anything. Approval
// stays in the terminal, by design (see SAFETY.md).
package dashboard

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Round is one Nexus call as shown on the dashboard.
type Round struct {
	Kind        string   `json:"kind"`
	ServedModel string   `json:"served_model,omitempty"`
	LatencyMs   int64    `json:"latency_ms"`
	Hypothesis  string   `json:"hypothesis,omitempty"`
	Requested   []string `json:"requested,omitempty"`
}

// Result is one plan command outcome as shown on the dashboard.
type Result struct {
	Command string `json:"command"`
	Skipped string `json:"skipped,omitempty"`
	Err     string `json:"error,omitempty"`
}

// Event is one structured incident event streamed to the page.
// Raw evidence logs are deliberately not included: the dashboard
// shows state, not machine logs.
type Event struct {
	Type       string    `json:"type"`
	At         time.Time `json:"at"`
	Message    string    `json:"message,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	Diagnosis  string    `json:"diagnosis,omitempty"`
	Confidence string    `json:"confidence,omitempty"`
	Hypotheses []string  `json:"hypotheses,omitempty"`
	Commands   []string  `json:"commands,omitempty"`
	Rounds     []Round   `json:"rounds,omitempty"`
	Results    []Result  `json:"results,omitempty"`
	Retry      bool      `json:"retry,omitempty"`
	Recovered  *bool     `json:"recovered,omitempty"`
	Report     string    `json:"report,omitempty"`
}

// maxHistory caps replayed events so a long-running agent does not
// grow memory without bound.
const maxHistory = 500

// Server is the dashboard event hub and HTTP handler.
type Server struct {
	mu      sync.Mutex
	history []Event
	subs    map[chan Event]struct{}
	http    *http.Server
	ln      net.Listener
}

// New returns an empty dashboard server. Call Start to listen.
func New() *Server {
	return &Server{subs: make(map[chan Event]struct{})}
}

// ValidateAddr rejects anything that is not a loopback bind address.
// The dashboard shows incident state, so it must never be reachable
// from the network, even though it cannot execute anything.
func ValidateAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("dashboard address %q: %w", addr, err)
	}
	if host == "" {
		return fmt.Errorf("dashboard address %q: host is required, use 127.0.0.1 (loopback only)", addr)
	}
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("dashboard address %q: only loopback addresses are allowed (127.0.0.1 or ::1)", addr)
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("dashboard address %q: invalid port %q", addr, port)
	}
	return nil
}

// Start validates the address, listens, and serves in the background.
func (s *Server) Start(addr string) error {
	if err := ValidateAddr(addr); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("dashboard listen %s: %w", addr, err)
	}
	s.ln = ln
	s.http = &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = s.http.Serve(ln) }()
	return nil
}

// Addr returns the actual listen address, or "" before Start.
func (s *Server) Addr() string {
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// Close stops the HTTP server.
func (s *Server) Close() error {
	if s.http == nil {
		return nil
	}
	return s.http.Close()
}

// Publish records an event and fans it out to connected pages.
// Slow subscribers drop events rather than blocking the agent:
// the incident loop must never wait on a browser tab.
func (s *Server) Publish(ev Event) {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, ev)
	if len(s.history) > maxHistory {
		s.history = append([]Event{}, s.history[len(s.history)-maxHistory:]...)
	}
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// ServeHTTP routes the two read-only endpoints. Anything that is
// not a GET is refused: there is nothing here to mutate.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed: dashboard is read-only", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	case "/events":
		s.serveEvents(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch := make(chan Event, 64)
	s.mu.Lock()
	replay := append([]Event{}, s.history...)
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	for _, ev := range replay {
		if !writeEvent(w, ev) {
			return
		}
	}
	flusher.Flush()
	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			if !writeEvent(w, ev) {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeEvent(w http.ResponseWriter, ev Event) bool {
	data, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", data)
	return err == nil
}

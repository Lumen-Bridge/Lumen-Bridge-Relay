package agent

import (
	"sync"
	"sync/atomic"
	"time"
)

// Status is a point-in-time view of the agent for the local panel.
type Status struct {
	Connected      bool      `json:"connected"`
	ConnectedSince time.Time `json:"connected_since"`
	LastRequest    time.Time `json:"last_request"`
	LastError      string    `json:"last_error"`
	Requests       uint64    `json:"requests"`
	E2ERequests    uint64    `json:"e2e_requests"`
	Rejected       uint64    `json:"rejected"`
}

type agentStats struct {
	mu             sync.Mutex
	connected      bool
	connectedSince time.Time
	lastRequest    time.Time
	lastError      string
	requests       atomic.Uint64
	e2eRequests    atomic.Uint64
	rejected       atomic.Uint64
}

func (s *agentStats) request() {
	s.requests.Add(1)
	s.mu.Lock()
	s.lastRequest = time.Now()
	s.mu.Unlock()
}

func (s *agentStats) e2e() { s.e2eRequests.Add(1) }

func (s *agentStats) reject() { s.rejected.Add(1) }

func (s *agentStats) connectedNow(ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok && !s.connected {
		s.connectedSince = time.Now()
	}
	if !ok {
		s.connectedSince = time.Time{}
	}
	s.connected = ok
}

func (s *agentStats) fail(message string) {
	s.mu.Lock()
	s.lastError = message
	s.mu.Unlock()
}

func (s *agentStats) snapshot() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{
		Connected:      s.connected,
		ConnectedSince: s.connectedSince,
		LastRequest:    s.lastRequest,
		LastError:      s.lastError,
		Requests:       s.requests.Load(),
		E2ERequests:    s.e2eRequests.Load(),
		Rejected:       s.rejected.Load(),
	}
}

// Status returns counters and the current relay connection state.
func (a *Agent) Status() Status {
	return a.stats.snapshot()
}

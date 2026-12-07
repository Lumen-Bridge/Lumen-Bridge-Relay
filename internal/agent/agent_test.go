package agent

import (
	"testing"
	"time"
)

func TestWSTransportBoundsHandshake(t *testing.T) {
	ws := newWSTransport(nil)
	if ws.ResponseHeaderTimeout != 20*time.Second {
		t.Fatalf("ResponseHeaderTimeout = %v", ws.ResponseHeaderTimeout)
	}
	if ws.TLSHandshakeTimeout != 10*time.Second {
		t.Fatalf("TLSHandshakeTimeout = %v", ws.TLSHandshakeTimeout)
	}

	// The chat client must stay unbounded: a local model can be silent for
	// minutes while it loads or computes the first token.
	chat := newTransport(nil)
	if chat.ResponseHeaderTimeout != 0 || chat.TLSHandshakeTimeout != 0 {
		t.Fatalf("chat transport got a timeout: %v / %v",
			chat.ResponseHeaderTimeout, chat.TLSHandshakeTimeout)
	}
}

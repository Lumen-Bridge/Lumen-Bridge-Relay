package relay_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/agent"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/e2e"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/protocol"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/relay"
)

const (
	deviceID    = "test-device"
	accessToken = "access-token-0123456789"
	agentSecret = "agent-secret-0123456789"
)

type stack struct {
	relay  *httptest.Server
	client *http.Client
	agent  *agent.Agent
	cancel context.CancelFunc
}

func newStack(t *testing.T) *stack {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	lm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"models":[{"id":"test-model"}]}`)
		case r.URL.Path == "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			sum := sha256.Sum256(body)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"len":%d,"sha":%q,"method":%q}`, len(body), hex.EncodeToString(sum[:]), r.Method)
		case r.URL.Path == "/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			for i := 0; i < 3; i++ {
				fmt.Fprintf(w, "data: %d\n\n", i)
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(120 * time.Millisecond)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(lm.Close)

	plugin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"version":"test"}`)
		case "/api/shutdown":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(plugin.Close)

	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"lms":"test"}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(bridge.Close)

	cfg := relay.Config{
		Listen:          "127.0.0.1:0",
		MaxBodyBytes:    4 << 20,
		ResponseTimeout: "10s",
		MaxStreams:      8,
		RatePerSecond:   1000,
		RateBurst:       1000,
		Devices: map[string]relay.Device{
			deviceID: {
				AgentSecret: agentSecret,
				AccessToken: accessToken,
			},
		},
	}
	relayServer := httptest.NewServer(relay.New(cfg, logger).Handler())
	t.Cleanup(relayServer.Close)

	agentCfg := agent.Config{
		RelayURL:    "ws" + strings.TrimPrefix(relayServer.URL, "http") + "/_tunnel",
		DeviceID:    deviceID,
		AgentSecret: agentSecret,
		Services: map[string]string{
			"lmstudio": lm.URL,
			"bridge":   bridge.URL,
			"plugin":   plugin.URL,
		},
		IdentityFile: filepath.Join(t.TempDir(), "identity.json"),
	}
	runner, err := agent.New(agentCfg, logger)
	if err != nil {
		t.Fatalf("agent: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = runner.Run(ctx) }()

	s := &stack{
		relay:  relayServer,
		client: &http.Client{Timeout: 15 * time.Second},
		agent:  runner,
		cancel: cancel,
	}
	s.waitOnline(t)
	return s
}

func (s *stack) waitOnline(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s.agent.Status().Connected {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent did not come online: %s", s.agent.Status().LastError)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// serviceForPath maps a public path to the local service the agent proxies it
// to. The relay routes by prefix; the E2E request carries the service name.
func serviceForPath(path string) string {
	switch {
	case strings.HasPrefix(path, "/v1/"), strings.HasPrefix(path, "/api/v1/"):
		return protocol.ServiceLMStudio
	case path == "/health", path == "/ps", path == "/load", path == "/unload",
		path == "/estimate", strings.HasPrefix(path, "/chat"):
		return protocol.ServiceBridge
	default:
		return protocol.ServicePlugin
	}
}

// request performs one call as the app would: encrypted end to end for every
// tunneled path. Relay-local endpoints and authentication failures stay
// plaintext because the relay answers them before the tunnel is involved.
func (s *stack) request(t *testing.T, method, path string, body io.Reader, token string) (*http.Response, []byte, error) {
	t.Helper()
	if path == "/_relay/status" || token != accessToken {
		req, err := http.NewRequest(method, s.relay.URL+"/d/"+deviceID+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("X-Relay-Token", token)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return resp, nil, err
		}
		return resp, data, nil
	}

	var payload []byte
	if body != nil {
		data, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		payload = data
	}
	key, err := e2e.ParsePublicKey(s.agent.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	status, data, err := s.e2eRequest(t, method, path, payload, serviceForPath(path), key)
	resp := &http.Response{
		StatusCode: status,
		Header:     http.Header{},
		Body:       io.NopCloser(bytes.NewReader(data)),
	}
	return resp, data, err
}

func TestRoutesAndAuth(t *testing.T) {
	s := newStack(t)

	resp, body, err := s.request(t, http.MethodGet, "/api/status", nil, accessToken)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("plugin status: %v %d %s", err, resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte(`"version":"test"`)) {
		t.Fatalf("unexpected plugin body: %s", body)
	}

	resp, body, err = s.request(t, http.MethodGet, "/health", nil, accessToken)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("bridge health: %v %d %s", err, resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte(`"lms":"test"`)) {
		t.Fatalf("unexpected bridge body: %s", body)
	}

	resp, body, err = s.request(t, http.MethodGet, "/api/v1/models", nil, accessToken)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("models: %v %d %s", err, resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte("test-model")) {
		t.Fatalf("unexpected models body: %s", body)
	}

	resp, body, err = s.request(t, http.MethodGet, "/_relay/status", nil, accessToken)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("relay status: %v %d %s", err, resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte(`"online":true`)) ||
		!bytes.Contains(body, []byte(`"version":"`+relay.Version+`"`)) {
		t.Fatalf("unexpected relay status: %s", body)
	}

	resp, _, err = s.request(t, http.MethodGet, "/_relay/status", nil, "")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("relay status without token: %v %d", err, resp.StatusCode)
	}

	resp, _, err = s.request(t, http.MethodGet, "/api/status", nil, "")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token: %v %d", err, resp.StatusCode)
	}

	resp, _, err = s.request(t, http.MethodGet, "/api/status", nil, "wrong-token-0123456789")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: %v %d", err, resp.StatusCode)
	}

	unknown := s.relay.URL + "/d/other/api/status"
	req, _ := http.NewRequest(http.MethodGet, unknown, nil)
	req.Header.Set("X-Relay-Token", accessToken)
	resp, err = s.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown device: %v %d", err, resp.StatusCode)
	}
	resp.Body.Close()
}

func TestStreamsLargeRequestBody(t *testing.T) {
	s := newStack(t)

	payload := bytes.Repeat([]byte("a"), 2<<20)
	sum := sha256.Sum256(payload)
	resp, body, err := s.request(t, http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload), accessToken)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	want := fmt.Sprintf(`"len":%d,"sha":%q`, len(payload), hex.EncodeToString(sum[:]))
	if !bytes.Contains(body, []byte(want)) {
		t.Fatalf("body was truncated or changed: %s", body)
	}
}

func TestStreamsSSEWithoutBuffering(t *testing.T) {
	s := newStack(t)
	key, err := e2e.ParsePublicKey(s.agent.PublicKey())
	if err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	status, stream, err := s.e2eStream(t, http.MethodGet, "/v1/events", protocol.ServiceLMStudio, key)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}

	var stamps []time.Time
	scanner := bufio.NewScanner(stream)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "data:") {
			stamps = append(stamps, time.Now())
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(stamps) != 3 {
		t.Fatalf("got %d events, want 3", len(stamps))
	}
	if stamps[0].Sub(started) > 800*time.Millisecond {
		t.Fatalf("first event arrived after %s, the relay is buffering", stamps[0].Sub(started))
	}
	if stamps[2].Sub(stamps[0]) < 150*time.Millisecond {
		t.Fatalf("events arrived together, the relay is buffering")
	}
}

// e2eStream opens an encrypted response and decrypts its frames lazily, so a
// test can measure when individual SSE events arrive.
type decryptedStream struct {
	body   io.ReadCloser
	reader *e2e.BodyReader
}

func (s *decryptedStream) Read(p []byte) (int, error) { return s.reader.Read(p) }

func (s *decryptedStream) Close() error { return s.body.Close() }

func (s *stack) e2eStream(t *testing.T, method, path, service string, agentKey []byte) (int, io.ReadCloser, error) {
	t.Helper()
	session, hello, err := e2e.NewClient(agentKey)
	if err != nil {
		return 0, nil, err
	}
	var wire bytes.Buffer
	wire.Write(hello)
	header, err := json.Marshal(protocol.OpenRequest{
		Service: service,
		Method:  method,
		Path:    path,
	})
	if err != nil {
		return 0, nil, err
	}
	if err := e2e.WriteFrame(&wire, session, header); err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequest(
		http.MethodPost,
		s.relay.URL+"/d/"+deviceID+"/_e2e",
		bytes.NewReader(wire.Bytes()),
	)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Relay-Token", accessToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, nil, fmt.Errorf("e2e stream: %s", data)
	}
	ack, err := e2e.ReadFrame(resp.Body, session)
	if err != nil {
		resp.Body.Close()
		return 0, nil, fmt.Errorf("e2e ack: %w", err)
	}
	if string(ack) != `{"ok":true}` {
		resp.Body.Close()
		return 0, nil, fmt.Errorf("unexpected e2e ack %q", ack)
	}
	headerFrame, err := e2e.ReadFrame(resp.Body, session)
	if err != nil {
		resp.Body.Close()
		return 0, nil, fmt.Errorf("e2e header: %w", err)
	}
	var response protocol.Response
	if err := json.Unmarshal(headerFrame, &response); err != nil {
		resp.Body.Close()
		return 0, nil, err
	}
	return response.Status, &decryptedStream{
		body:   resp.Body,
		reader: e2e.NewBodyReader(resp.Body, session),
	}, nil
}

func TestPlaintextRequestsAreRejected(t *testing.T) {
	s := newStack(t)
	req, err := http.NewRequest(http.MethodGet, s.relay.URL+"/d/"+deviceID+"/api/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Relay-Token", accessToken)
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUpgradeRequired || !bytes.Contains(data, []byte("e2e_required")) {
		t.Fatalf("plaintext request = %d %s", resp.StatusCode, data)
	}
	if s.agent.Status().Rejected == 0 {
		t.Fatal("the rejected request was not counted")
	}
	if s.agent.Status().Requests == 0 {
		t.Fatal("the request was not counted")
	}
}

func TestOfflineAgentReturns503(t *testing.T) {
	s := newStack(t)
	s.cancel()

	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, _, err := s.request(t, http.MethodGet, "/api/status", nil, accessToken)
		if err == nil && resp.StatusCode == http.StatusServiceUnavailable {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent stayed online: %v %d", err, resp.StatusCode)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRelayStatusWhenOffline(t *testing.T) {
	s := newStack(t)
	s.cancel()

	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, body, err := s.request(t, http.MethodGet, "/_relay/status", nil, accessToken)
		if err == nil &&
			resp.StatusCode == http.StatusOK &&
			bytes.Contains(body, []byte(`"online":false`)) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay status did not go offline: %v %d %s", err, resp.StatusCode, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestShutdownNeedsConfirmation(t *testing.T) {
	s := newStack(t)
	key, err := e2e.ParsePublicKey(s.agent.PublicKey())
	if err != nil {
		t.Fatal(err)
	}

	status, _, err := s.e2eRequest(t, http.MethodPost, "/api/shutdown", nil, protocol.ServicePlugin, key)
	if err != nil || status != http.StatusForbidden {
		t.Fatalf("shutdown without confirmation: %v %d", err, status)
	}

	status, _, err = s.e2eRequestHeaders(
		t,
		http.MethodPost,
		"/api/shutdown",
		nil,
		protocol.ServicePlugin,
		key,
		map[string][]string{"X-Relay-Confirm": {"shutdown"}},
	)
	if err != nil || status != http.StatusOK {
		t.Fatalf("shutdown with confirmation: %v %d", err, status)
	}
}

// e2eRequest performs one end-to-end encrypted call through the relay. The
// relay only receives the opaque `_e2e` body.
func (s *stack) e2eRequest(
	t *testing.T,
	method, path string,
	body []byte,
	service string,
	agentKey []byte,
) (int, []byte, error) {
	t.Helper()
	return s.e2eRequestHeaders(t, method, path, body, service, agentKey, nil)
}

// e2eRequestHeaders is e2eRequest with extra headers inside the encrypted
// frame, so tests can exercise agent-side header checks.
func (s *stack) e2eRequestHeaders(
	t *testing.T,
	method, path string,
	body []byte,
	service string,
	agentKey []byte,
	headers map[string][]string,
) (int, []byte, error) {
	t.Helper()
	return e2eCall(t, s.client, s.relay.URL, deviceID, accessToken, method, path, body, service, agentKey, headers)
}

// e2eCall performs one encrypted call against an explicit relay URL, device
// and access token. Tests that build their own relay reuse it.
func e2eCall(
	t *testing.T,
	client *http.Client,
	relayURL, device, token string,
	method, path string,
	body []byte,
	service string,
	agentKey []byte,
	headers map[string][]string,
) (int, []byte, error) {
	t.Helper()

	session, hello, err := e2e.NewClient(agentKey)
	if err != nil {
		return 0, nil, err
	}
	var wire bytes.Buffer
	wire.Write(hello)

	requestHeaders := map[string][]string{"Content-Type": {"application/json"}}
	for key, values := range headers {
		requestHeaders[key] = values
	}
	header, err := json.Marshal(protocol.OpenRequest{
		Service: service,
		Method:  method,
		Path:    path,
		Headers: requestHeaders,
		Body:    len(body) > 0,
	})
	if err != nil {
		return 0, nil, err
	}
	if err := e2e.WriteFrame(&wire, session, header); err != nil {
		return 0, nil, err
	}
	for offset := 0; offset < len(body); offset += protocol.MaxDataPayload {
		end := offset + protocol.MaxDataPayload
		if end > len(body) {
			end = len(body)
		}
		if err := e2e.WriteFrame(&wire, session, body[offset:end]); err != nil {
			return 0, nil, err
		}
	}

	req, err := http.NewRequest(
		http.MethodPost,
		relayURL+"/d/"+device+"/_e2e",
		bytes.NewReader(wire.Bytes()),
	)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Relay-Token", token)
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, data, nil
	}

	reader := bytes.NewReader(data)
	ack, err := e2e.ReadFrame(reader, session)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("e2e ack: %w", err)
	}
	if string(ack) != `{"ok":true}` {
		return resp.StatusCode, nil, fmt.Errorf("unexpected e2e ack %q", ack)
	}

	headerFrame, err := e2e.ReadFrame(reader, session)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("e2e header: %w", err)
	}
	var response protocol.Response
	if err := json.Unmarshal(headerFrame, &response); err != nil {
		return resp.StatusCode, nil, err
	}

	var out bytes.Buffer
	for {
		frame, err := e2e.ReadFrame(reader, session)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return response.Status, nil, err
		}
		out.Write(frame)
	}
	return response.Status, out.Bytes(), nil
}

func TestEndToEndEncryptionThroughRelay(t *testing.T) {
	s := newStack(t)
	key, err := e2e.ParsePublicKey(s.agent.PublicKey())
	if err != nil {
		t.Fatal(err)
	}

	status, body, err := s.e2eRequest(t, http.MethodGet, "/api/status", nil, "plugin", key)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK || !bytes.Contains(body, []byte(`"version":"test"`)) {
		t.Fatalf("plugin status: %d %s", status, body)
	}

	payload := bytes.Repeat([]byte("b"), 2<<20)
	sum := sha256.Sum256(payload)
	status, body, err = s.e2eRequest(
		t,
		http.MethodPost,
		"/v1/chat/completions",
		payload,
		"lmstudio",
		key,
	)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK {
		t.Fatalf("chat status %d: %s", status, body)
	}
	want := fmt.Sprintf(`"len":%d,"sha":%q`, len(payload), hex.EncodeToString(sum[:]))
	if !bytes.Contains(body, []byte(want)) {
		t.Fatalf("encrypted body was truncated or changed: %s", body)
	}
}

func TestEndToEndWrongKeyIsRejected(t *testing.T) {
	s := newStack(t)
	other, err := e2e.LoadOrCreateIdentity(filepath.Join(t.TempDir(), "other.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.e2eRequest(
		t,
		http.MethodGet,
		"/api/status",
		nil,
		"plugin",
		other.Public,
	); err == nil {
		t.Fatal("a request encrypted for another key was accepted")
	}
}

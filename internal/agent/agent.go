// Package agent runs next to LM Studio, keeps an outbound WebSocket to the
// relay and forwards tunneled requests to the local services.
package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/e2e"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/protocol"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/tunnel"
)

const maxStreams = 64

// Version is reported during enrollment and in the agent metadata header.
const Version = "0.5.1"

// agentMaxBody bounds the decrypted E2E request body that the agent buffers
// before it answers. It matches the relay's default max_body_bytes.
const agentMaxBody = 16 << 20

var errShutdownBlocked = errors.New("shutdown is disabled")

var hopHeaders = map[string]bool{
	"Connection":          true,
	"Proxy-Connection":    true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

// Agent is the outbound tunnel client.
type Agent struct {
	cfgMu    sync.RWMutex
	cfg      Config
	log      *slog.Logger
	client   *http.Client
	wsClient *http.Client
	slots    chan struct{}
	identity atomic.Pointer[e2e.Identity]
	stats    agentStats

	reconnectMu sync.Mutex
	reconnect   context.CancelFunc
	reconnectCh chan struct{}
}

// New validates the configuration and builds the HTTP clients.
func New(cfg Config, logger *slog.Logger) (*Agent, error) {
	if logger == nil {
		logger = slog.Default()
	}
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.IdentityFile == "" {
		path, err := e2e.DefaultIdentityPath()
		if err != nil {
			return nil, err
		}
		cfg.IdentityFile = path
	}
	identity, err := e2e.LoadOrCreateIdentity(cfg.IdentityFile)
	if err != nil {
		return nil, err
	}
	logger.Info("e2e identity",
		"public_key", identity.PublicKey(),
		"fingerprint", identity.Fingerprint(),
	)

	var tlsConfig *tls.Config
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("agent: ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("agent: ca_file contains no certificates")
		}
		tlsConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}

	runner := &Agent{
		cfg:         cfg,
		log:         logger,
		client:      &http.Client{Transport: newTransport(tlsConfig)},
		wsClient:    &http.Client{Transport: newWSTransport(tlsConfig)},
		slots:       make(chan struct{}, maxStreams),
		reconnectCh: make(chan struct{}, 1),
	}
	runner.identity.Store(identity)
	return runner, nil
}

// config returns a snapshot of the current configuration. The local panel may
// replace it after enrollment, so no caller keeps a direct reference.
func (a *Agent) config() Config {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.cfg
}

// Config returns the configuration the agent is currently using.
func (a *Agent) Config() Config {
	return a.config()
}

// Reload applies a configuration written by the panel and restarts the relay
// session without stopping the process. The environment can run the agent
// under systemd or a Windows task that does not restart it on exit.
func (a *Agent) Reload(path string) error {
	cfg, err := LoadConfig(path)
	if err != nil {
		return err
	}
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return err
	}
	if cfg.IdentityFile == "" {
		identityPath, err := e2e.DefaultIdentityPath()
		if err != nil {
			return err
		}
		cfg.IdentityFile = identityPath
	}
	identity, err := e2e.LoadOrCreateIdentity(cfg.IdentityFile)
	if err != nil {
		return err
	}
	a.cfgMu.Lock()
	a.cfg = cfg
	a.cfgMu.Unlock()
	a.identity.Store(identity)
	a.log.Info("configuration reloaded", "device", cfg.DeviceID, "relay", cfg.RelayURL)
	a.Reconnect()
	return nil
}

// Reconnect drops the current WebSocket so Run dials the relay again with the
// current configuration.
func (a *Agent) Reconnect() {
	select {
	case a.reconnectCh <- struct{}{}:
	default:
	}
	a.reconnectMu.Lock()
	cancel := a.reconnect
	a.reconnectMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *Agent) consumeReconnect() bool {
	select {
	case <-a.reconnectCh:
		return true
	default:
		return false
	}
}

// metadataHeader describes the machine to the relay: instance id, version,
// LAN endpoints for mixed mode and the E2E public key.
func (a *Agent) metadataHeader() string {
	cfg := a.config()
	local := LocalEndpoints(cfg, cfg.RelayURL)
	info := map[string]any{
		"instance_id":    cfg.InstanceID,
		"version":        Version,
		"local":          local,
		"e2e_public_key": a.PublicKey(),
	}
	if cfg.LMStudioToken != "" {
		info["api_key"] = cfg.LMStudioToken
	}
	if token := a.pluginToken(); token != "" {
		info["plugin_token"] = token
	}
	data, err := json.Marshal(info)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// PublicKey is the base64 X25519 key the app pins for E2E.
func (a *Agent) PublicKey() string {
	identity := a.identity.Load()
	if identity == nil {
		return ""
	}
	return identity.PublicKey()
}

// Fingerprint is the grouped SHA-256 of the identity key.
func (a *Agent) Fingerprint() string {
	identity := a.identity.Load()
	if identity == nil {
		return ""
	}
	return identity.Fingerprint()
}

// newWSTransport bounds only the WebSocket handshake. A dead route used to
// leave the agent stuck in dial for minutes; the normal request client must
// stay unbounded because a local model may take minutes before its headers.
func newWSTransport(tlsConfig *tls.Config) *http.Transport {
	transport := newTransport(tlsConfig)
	transport.ResponseHeaderTimeout = 20 * time.Second
	transport.TLSHandshakeTimeout = 10 * time.Second
	return transport
}

func newTransport(tlsConfig *tls.Config) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 0,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
		TLSClientConfig:       tlsConfig,
	}
}

// Run keeps the tunnel alive until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	go a.syncShares(ctx)
	backoff := time.Second
	for {
		started := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if a.consumeReconnect() {
			a.log.Info("relay session restarted after a configuration change")
			backoff = time.Second
			continue
		}
		if time.Since(started) > 30*time.Second {
			backoff = time.Second
		}
		a.log.Warn("relay session ended", "error", err, "retry_in", backoff.Round(time.Millisecond))
		delay := time.Duration(float64(backoff) * (0.8 + 0.4*rand.Float64()))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (a *Agent) session(parent context.Context) error {
	cfg := a.config()
	ctx, cancel := context.WithCancel(parent)
	a.reconnectMu.Lock()
	a.reconnect = cancel
	a.reconnectMu.Unlock()
	defer func() {
		a.reconnectMu.Lock()
		a.reconnect = nil
		a.reconnectMu.Unlock()
		cancel()
		a.stats.connectedNow(false)
	}()

	header := http.Header{}
	header.Set("X-Device", cfg.DeviceID)
	header.Set("Authorization", "Bearer "+cfg.AgentSecret)
	if info := a.metadataHeader(); info != "" {
		header.Set("X-Agent-Info", info)
	}

	ws, resp, err := websocket.Dial(ctx, cfg.RelayURL, &websocket.DialOptions{
		HTTPHeader:      header,
		HTTPClient:      a.wsClient,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		if parent.Err() != nil {
			return parent.Err()
		}
		message := err.Error()
		if resp != nil {
			message = resp.Status + ": " + message
			a.stats.fail(message)
			return fmt.Errorf("dial relay: %s (%w)", resp.Status, err)
		}
		a.stats.fail(message)
		return fmt.Errorf("dial relay: %w", err)
	}

	a.log.Info("relay connected", "url", cfg.RelayURL, "device", cfg.DeviceID)
	a.stats.connectedNow(true)
	conn := tunnel.NewConn(ctx, ws, a.handleOpen)
	<-conn.Done()
	err = conn.Err()
	if err != nil && parent.Err() == nil {
		a.stats.fail(err.Error())
	}
	return err
}

func (a *Agent) handleOpen(stream *tunnel.Stream, req protocol.OpenRequest) {
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		stream.Reset("agent busy")
		return
	}

	started := time.Now()
	status := 0
	a.stats.request()
	defer func() {
		a.log.Info("relay request",
			"service", req.Service,
			"status", status,
			"ms", time.Since(started).Milliseconds(),
			"out_bytes", stream.BytesOut(),
		)
	}()

	// The agent only accepts end-to-end encrypted traffic. Plaintext requests
	// through the relay would expose prompts and keys to the relay host, so
	// they are refused instead of silently proxied.
	if req.Service != protocol.ServiceE2E {
		a.stats.reject()
		status = http.StatusUpgradeRequired
		writeAgentError(stream, status, "e2e_required")
		return
	}
	a.stats.e2e()
	status = a.handleE2E(stream)
}

// handleE2E decrypts one request, proxies it and encrypts the response.
// The relay only sees opaque frames on the `e2e` service.
func (a *Agent) handleE2E(stream *tunnel.Stream) int {
	identity := a.identity.Load()
	if identity == nil {
		stream.Reset("e2e is not configured")
		return 0
	}
	// The relay needs an outer 200 before it starts streaming opaque frames.
	// It is sent after the request body is read so a large upload never races
	// with an early response.
	reader := stream.Reader()

	hello := make([]byte, e2e.HelloSize)
	if _, err := io.ReadFull(reader, hello); err != nil {
		_ = sendE2EOuter(stream)
		stream.Reset("e2e hello failed")
		return 0
	}
	session, err := e2e.NewAgentSession(identity, hello)
	if err != nil {
		_ = sendE2EOuter(stream)
		stream.Reset("e2e handshake failed")
		return 0
	}
	if err := e2e.WriteFrame(stream, session, []byte(`{"ok":true}`)); err != nil {
		return 0
	}

	headerFrame, err := e2e.ReadFrame(reader, session)
	if err != nil {
		_ = sendE2EOuter(stream)
		stream.Reset("e2e header failed")
		return 0
	}
	var req protocol.OpenRequest
	if err := json.Unmarshal(headerFrame, &req); err != nil {
		_ = sendE2EOuter(stream)
		stream.Reset("e2e header failed")
		return 0
	}
	req.Headers = canonicalHeaders(req.Headers)

	target, err := a.target(req)
	if err != nil {
		_ = sendE2EOuter(stream)
		if errors.Is(err, errShutdownBlocked) {
			writeE2EError(stream, session, http.StatusForbidden, "shutdown is disabled")
			return http.StatusForbidden
		}
		writeE2EError(stream, session, http.StatusBadRequest, err.Error())
		return http.StatusBadRequest
	}

	var bodyBytes []byte
	if req.Body {
		bodyBytes, err = io.ReadAll(io.LimitReader(
			e2e.NewBodyReader(reader, session),
			agentMaxBody+1,
		))
		if err != nil {
			_ = sendE2EOuter(stream)
			stream.Reset("e2e body failed")
			return 0
		}
		if len(bodyBytes) > agentMaxBody {
			_ = sendE2EOuter(stream)
			writeE2EError(stream, session, http.StatusRequestEntityTooLarge, "request body too large")
			return http.StatusRequestEntityTooLarge
		}
	}

	if err := sendE2EOuter(stream); err != nil {
		return 0
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stream.ResetChan():
			cancel()
		case <-ctx.Done():
		}
	}()

	var body io.Reader
	if req.Body {
		body = bytes.NewReader(bodyBytes)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, target, body)
	if err != nil {
		writeE2EError(stream, session, http.StatusBadRequest, "invalid request")
		return http.StatusBadRequest
	}
	a.ensureServiceAuth(httpReq, req.Service)
	addForwardHeaders(httpReq, req.Headers)

	resp, err := a.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		writeE2EError(stream, session, http.StatusBadGateway, "local service unavailable")
		return http.StatusBadGateway
	}
	defer resp.Body.Close()

	header, err := json.Marshal(protocol.Response{
		Status:  resp.StatusCode,
		Headers: responseHeaders(resp.Header),
	})
	if err != nil {
		stream.Reset("e2e response failed")
		return 0
	}
	if err := e2e.WriteFrame(stream, session, header); err != nil {
		return 0
	}

	buf := make([]byte, protocol.MaxDataPayload)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if err := e2e.WriteFrame(stream, session, buf[:n]); err != nil {
				return resp.StatusCode
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			stream.Reset("local read failed")
			return resp.StatusCode
		}
	}
	_ = stream.CloseWrite()
	return resp.StatusCode
}

func sendE2EOuter(stream *tunnel.Stream) error {
	return stream.SendResponse(http.StatusOK, map[string][]string{
		"Content-Type": {"application/octet-stream"},
	})
}

func writeE2EError(stream *tunnel.Stream, session *e2e.Session, status int, message string) {
	header, _ := json.Marshal(protocol.Response{
		Status:  status,
		Headers: map[string][]string{"Content-Type": {"application/json; charset=utf-8"}},
	})
	if e2e.WriteFrame(stream, session, header) != nil {
		return
	}
	body, _ := json.Marshal(map[string]string{"error": message})
	_ = e2e.WriteFrame(stream, session, body)
	_ = stream.CloseWrite()
}

func (a *Agent) ensureServiceAuth(req *http.Request, service string) {
	if req.Header.Get("Authorization") != "" {
		return
	}
	var token string
	switch service {
	case protocol.ServiceLMStudio:
		token = strings.TrimSpace(a.config().LMStudioToken)
	case protocol.ServicePlugin, protocol.ServiceBridge:
		token = a.pluginToken()
	default:
		return
	}
	if token == "" {
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
}

// pluginToken reads the lm-computer token used by both the plugin and the GPU
// bridge. It is also reported to the relay for account profiles.
func (a *Agent) pluginToken() string {
	path := strings.TrimSpace(a.config().PluginTokenFile)
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func canonicalHeaders(headers map[string][]string) map[string][]string {
	if headers == nil {
		return nil
	}
	out := make(map[string][]string, len(headers))
	for key, values := range headers {
		out[textproto.CanonicalMIMEHeaderKey(key)] = values
	}
	return out
}

func addForwardHeaders(dst *http.Request, headers map[string][]string) {
	for key, values := range headers {
		canonical := textproto.CanonicalMIMEHeaderKey(key)
		if hopHeaders[canonical] || canonical == "Host" || canonical == "Content-Length" || canonical == "X-Relay-Confirm" {
			continue
		}
		for _, value := range values {
			dst.Header.Add(canonical, value)
		}
	}
}

func (a *Agent) target(req protocol.OpenRequest) (string, error) {
	cfg := a.config()
	base, ok := cfg.Services[req.Service]
	if !ok {
		return "", fmt.Errorf("service %q is not configured", req.Service)
	}
	if !allowedMethod(req.Method) {
		return "", fmt.Errorf("method %q is not allowed", req.Method)
	}
	if strings.HasPrefix(req.Path, "//") {
		return "", fmt.Errorf("invalid path")
	}
	u, err := url.ParseRequestURI(req.Path)
	if err != nil || u.IsAbs() || u.Host != "" {
		return "", fmt.Errorf("invalid path")
	}
	if u.Path == "" || path.Clean(u.Path) != u.Path {
		return "", fmt.Errorf("invalid path")
	}
	if req.Service == protocol.ServicePlugin && u.Path == "/api/shutdown" && !cfg.AllowShutdown {
		if !strings.EqualFold(headerValue(req.Headers, "X-Relay-Confirm"), "shutdown") {
			return "", errShutdownBlocked
		}
	}
	return strings.TrimRight(base, "/") + req.Path, nil
}

func allowedMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return true
	default:
		return false
	}
}

func headerValue(headers map[string][]string, key string) string {
	return http.Header(headers).Get(key)
}

func responseHeaders(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for key, values := range h {
		canonical := textproto.CanonicalMIMEHeaderKey(key)
		if hopHeaders[canonical] {
			continue
		}
		out[canonical] = append([]string(nil), values...)
	}
	return out
}

func writeAgentError(stream *tunnel.Stream, status int, message string) {
	body, _ := json.Marshal(map[string]string{"error": message})
	_ = stream.SendResponse(status, map[string][]string{
		"Content-Type": {"application/json; charset=utf-8"},
	})
	_, _ = stream.Write(body)
	_ = stream.CloseWrite()
}

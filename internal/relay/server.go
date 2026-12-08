package relay

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/panel"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/protocol"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/store"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/tunnel"
)

// Server is the public relay HTTP handler.
type Server struct {
	cfg             Config
	hub             *hub
	log             *slog.Logger
	responseTimeout time.Duration
	started         time.Time
	store           *store.Store
	panel           *panel.Server

	limitMu     sync.Mutex
	loginLimits map[string]attemptWindow
}

type attemptWindow struct {
	count int
	until time.Time
}

// Version is reported by the status endpoint.
const Version = "0.7.3"

// New builds a relay from the legacy relay.json device list. It has no panel
// and no SQLite database; tests and existing deployments can keep using it.
func New(cfg Config, logger *slog.Logger) *Server {
	return newServer(cfg, logger)
}

// NewWithStore builds a relay backed by accounts, devices and tokens in SQLite.
func NewWithStore(cfg Config, st *store.Store, logger *slog.Logger) (*Server, error) {
	s := newServer(cfg, logger)
	s.store = st
	if cfg.PanelEnabledValue() && st != nil {
		p, err := panel.New(st, panel.Config{
			BasePath:          cfg.PanelPath,
			PublicURL:         cfg.PublicURL,
			CookieSecure:      cfg.CookieSecureValue(),
			SessionTTL:        time.Duration(cfg.PanelSessionHours) * time.Hour,
			Version:           Version,
			DBPath:            cfg.DBPath,
			MaxDevicesPerUser: cfg.MaxDevicesPerUser,
			EnrollmentEnabled: cfg.EnrollmentEnabled(),
			UpdateEnabled:     cfg.UpdateEnabledValue(),
			UpdateRequestFile: cfg.UpdateRequestFile,
			UpdateStatusFile:  cfg.UpdateStatusFile,
			UpdateRepo:        cfg.UpdateRepo,
		}, func(deviceID string) (bool, int) {
			sess := s.hub.get(deviceID)
			if sess == nil {
				return false, 0
			}
			return true, sess.conn.ActiveStreams()
		}, logger)
		if err != nil {
			return nil, err
		}
		s.panel = p
	}
	return s, nil
}

func newServer(cfg Config, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	cfg.applyDefaults()
	timeout, err := cfg.ResponseDuration()
	if err != nil {
		timeout = 5 * time.Minute
	}
	return &Server{
		cfg:             cfg,
		hub:             newHub(),
		log:             logger,
		responseTimeout: timeout,
		started:         time.Now(),
		loginLimits:     make(map[string]attemptWindow),
	}
}

// PanelURL is empty when the panel is disabled.
func (s *Server) PanelURL() string {
	if s.panel == nil {
		return ""
	}
	return s.panel.URL()
}

// Handler returns the HTTP handler so it can be mounted in tests or behind
// another server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/_tunnel", s.handleTunnel)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/api/agent/enroll", s.handleEnroll)
	mux.HandleFunc("/api/agent/shares", s.handleAgentShares)
	mux.HandleFunc("/api/agent/access", s.handleAgentAccess)
	mux.HandleFunc("/api/auth/login", s.handleLogin)
	mux.HandleFunc("/api/auth/refresh", s.handleRefresh)
	mux.HandleFunc("/api/auth/logout", s.handleLogout)
	mux.HandleFunc("/api/auth/devices", s.handleDevices)
	mux.HandleFunc("/api/auth/pairing", s.handlePairing)
	mux.HandleFunc("/api/sync/devices", s.handleSyncDevices)
	mux.HandleFunc("/api/sync/devices/revoke", s.handleSyncDeviceRevoke)
	mux.HandleFunc("/api/sync/key", s.handleSyncKey)
	mux.HandleFunc("/api/sync/changes", s.handleSyncChanges)
	mux.HandleFunc("/api/sync/blobs/", s.handleSyncBlob)
	mux.HandleFunc("/api/sync/status", s.handleSyncStatus)
	mux.HandleFunc("/d/{device}/{rest...}", s.handleProxy)
	return mux
}

// Run serves the relay, and the panel on a separate listener when enabled.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 2)
	go func() { errCh <- srv.ListenAndServe() }()

	var panelSrv *http.Server
	if s.panel != nil && s.cfg.PanelEnabledValue() {
		panelSrv = &http.Server{
			Addr:              s.cfg.PanelListen,
			Handler:           s.panel.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
		go func() { errCh <- panelSrv.ListenAndServe() }()
		s.log.Info("panel listening", "addr", s.cfg.PanelListen, "path", s.panel.BasePath(), "url", s.panel.URL())
	}

	s.log.Info("relay listening", "addr", s.cfg.Listen, "legacy_devices", len(s.cfg.Devices))

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		if panelSrv != nil {
			_ = panelSrv.Shutdown(shutdownCtx)
		}
		<-errCh
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleTunnel authenticates and registers the agent's outbound WebSocket.
func (s *Server) handleTunnel(w http.ResponseWriter, r *http.Request) {
	deviceID := r.Header.Get("X-Device")
	secret := bearer(r.Header.Get("Authorization"))

	if s.store != nil {
		device, err := s.store.VerifyAgent(deviceID, secret)
		if err != nil {
			status := http.StatusUnauthorized
			if errors.Is(err, store.ErrNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]string{"error": "unauthorized"})
			return
		}
		s.applyAgentInfo(device.ID, r.Header.Get("X-Agent-Info"))
	} else {
		dev, ok := s.cfg.Devices[deviceID]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown device"})
			return
		}
		if !secureEqual(secret, dev.AgentSecret) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		s.log.Warn("agent upgrade failed", "device", deviceID, "error", err)
		return
	}

	conn := tunnel.NewConn(r.Context(), ws, func(stream *tunnel.Stream, _ protocol.OpenRequest) {
		stream.Reset("relay does not accept streams")
	})
	sess := newSession(deviceID, conn, s.cfg.MaxStreams, s.cfg.RatePerSecond, s.cfg.RateBurst)
	s.hub.add(sess)
	s.log.Info("agent connected", "device", deviceID)

	<-conn.Done()
	s.hub.remove(deviceID, conn)
	conn.Close()
	s.log.Info("agent disconnected", "device", deviceID, "error", conn.Err())
}

// applyAgentInfo stores the LAN addresses and E2E key reported by the agent.
// The header is a base64 JSON object. Bad metadata is ignored: it is only a
// convenience for the app, never an authorization decision.
func (s *Server) applyAgentInfo(deviceID, header string) {
	if s.store == nil || strings.TrimSpace(header) == "" || len(header) > 8*1024 {
		return
	}
	raw, err := base64.RawURLEncoding.DecodeString(header)
	if err != nil {
		raw, err = base64.StdEncoding.DecodeString(header)
	}
	if err != nil {
		return
	}
	var info struct {
		InstanceID string `json:"instance_id"`
		Version    string `json:"version"`
		Local      struct {
			LMStudio string `json:"lmstudio"`
			Bridge   string `json:"bridge"`
			Plugin   string `json:"plugin"`
		} `json:"local"`
		E2EPublicKey string `json:"e2e_public_key"`
		APIKey       string `json:"api_key"`
		PluginToken  string `json:"plugin_token"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return
	}
	if err := s.store.UpdateDeviceMeta(deviceID, info.Local.LMStudio, info.Local.Bridge, info.Local.Plugin, info.E2EPublicKey, info.Version, ""); err != nil {
		s.log.Warn("agent metadata", "device", deviceID, "error", err)
	}
	if info.APIKey != "" || info.PluginToken != "" {
		if err := s.store.UpdateDeviceSecrets(deviceID, info.APIKey, info.PluginToken); err != nil {
			s.log.Warn("agent secrets", "device", deviceID, "error", err)
		}
	}
}

// handleProxy authenticates the app and forwards one request to the agent.
func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	status := 0
	written := 0
	deviceID := r.PathValue("device")
	rest := r.PathValue("rest")

	defer func() {
		s.log.Info("relay request",
			"device", deviceID,
			"status", status,
			"ms", time.Since(started).Milliseconds(),
			"bytes", written,
		)
	}()

	if deviceID == "" || rest == "" {
		status = http.StatusNotFound
		writeJSON(w, status, map[string]string{"error": "not found"})
		return
	}
	path := rest
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	var allows func(string) bool
	if s.store != nil {
		device, code, message := s.authorizeStoredDevice(r, deviceID)
		if code != 0 {
			status = code
			writeJSON(w, status, map[string]string{"error": message})
			return
		}
		allows = func(service string) bool { return deviceAllows(device, service) }
	} else {
		dev, ok := s.cfg.Devices[deviceID]
		if !ok {
			status = http.StatusNotFound
			writeJSON(w, status, map[string]string{"error": "unknown device"})
			return
		}
		if !secureEqual(r.Header.Get("X-Relay-Token"), dev.AccessToken) {
			status = http.StatusUnauthorized
			writeJSON(w, status, map[string]string{"error": "unauthorized"})
			return
		}
		allows = dev.allows
	}

	// The status endpoint is answered by the relay itself: it must work even
	// when the agent is offline.
	if path == "/_relay/status" {
		sess := s.hub.get(deviceID)
		online := sess != nil
		streams := 0
		if online {
			streams = sess.conn.ActiveStreams()
		}
		status = http.StatusOK
		writeJSON(w, status, map[string]any{
			"ok":        true,
			"online":    online,
			"streams":   streams,
			"version":   Version,
			"uptime_ms": time.Since(s.started).Milliseconds(),
		})
		return
	}

	service, ok := routeService(path)
	if !ok {
		status = http.StatusNotFound
		writeJSON(w, status, map[string]string{"error": "not found"})
		return
	}
	if !allows(service) {
		status = http.StatusForbidden
		writeJSON(w, status, map[string]string{"error": "service is not exposed"})
		return
	}
	if r.ContentLength > s.cfg.MaxBodyBytes {
		status = http.StatusRequestEntityTooLarge
		writeJSON(w, status, map[string]string{"error": "request body too large"})
		return
	}

	sess := s.hub.get(deviceID)
	if sess == nil {
		status = http.StatusServiceUnavailable
		w.Header().Set("Retry-After", "5")
		writeJSON(w, status, map[string]string{"error": "agent offline"})
		return
	}
	if !sess.limiter.allow() {
		status = http.StatusTooManyRequests
		writeJSON(w, status, map[string]string{"error": "too many requests"})
		return
	}

	select {
	case sess.slots <- struct{}{}:
		defer func() { <-sess.slots }()
	default:
		status = http.StatusTooManyRequests
		writeJSON(w, status, map[string]string{"error": "too many streams"})
		return
	}

	open := protocol.OpenRequest{
		Service: service,
		Method:  r.Method,
		Path:    path,
		Headers: relayRequestHeaders(r.Header),
		Body:    r.ContentLength != 0,
	}
	if r.URL.RawQuery != "" {
		open.Path += "?" + r.URL.RawQuery
	}

	stream, err := sess.conn.OpenStream(open)
	if err != nil {
		status = http.StatusBadGateway
		writeJSON(w, status, map[string]string{"error": "agent connection lost"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes)
	go s.copyRequestBody(r, stream)

	var resp protocol.Response
	select {
	case resp = <-stream.ResponseChan():
	case <-stream.ResetChan():
		status = http.StatusBadGateway
		writeJSON(w, status, map[string]string{"error": "agent reset the stream"})
		return
	case <-time.After(s.responseTimeout):
		stream.Reset("response timeout")
		status = http.StatusGatewayTimeout
		writeJSON(w, status, map[string]string{"error": "agent response timeout"})
		return
	case <-r.Context().Done():
		stream.Reset("client disconnected")
		return
	}

	if resp.Status < 100 || resp.Status > 599 {
		resp.Status = http.StatusBadGateway
	}
	applyResponseHeaders(w.Header(), resp.Headers)
	if service == protocol.ServiceE2E {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
	}
	status = resp.Status
	w.WriteHeader(status)
	flush(w)

	for {
		chunk, ok, err := stream.NextContext(r.Context())
		if err != nil {
			if r.Context().Err() != nil {
				stream.Reset("client disconnected")
			}
			return
		}
		if !ok {
			return
		}
		n, err := w.Write(chunk)
		written += n
		if err != nil {
			stream.Reset("client write failed")
			return
		}
		flush(w)
	}
}

// authorizeStoredDevice verifies an app access token and the device ownership.
func (s *Server) authorizeStoredDevice(r *http.Request, deviceID string) (*store.Device, int, string) {
	token, user, tokenDevice, err := s.store.VerifyToken(r.Header.Get("X-Relay-Token"))
	if err != nil {
		return nil, http.StatusUnauthorized, "unauthorized"
	}
	device, err := s.store.DeviceByID(deviceID)
	if err != nil {
		return nil, http.StatusNotFound, "unknown device"
	}
	if device.Revoked() {
		return nil, http.StatusForbidden, "device is revoked"
	}
	if tokenDevice != nil && tokenDevice.ID != device.ID {
		return nil, http.StatusUnauthorized, "token belongs to another device"
	}
	if tokenDevice == nil && !user.IsAdmin() {
		allowed, err := s.store.DeviceAccess(device, user.ID)
		if err != nil {
			return nil, http.StatusInternalServerError, "access check failed"
		}
		if !allowed {
			return nil, http.StatusForbidden, "no access to this device"
		}
	}
	_ = token
	return device, 0, ""
}

func deviceAllows(device *store.Device, service string) bool {
	if service == protocol.ServiceE2E || len(device.Services) == 0 {
		return true
	}
	return slices.Contains(device.Services, service)
}

// ---------------------------------------------------------------- auth API

func (s *Server) handlePairing(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	token, user, _, err := s.store.VerifyToken(bearer(r.Header.Get("Authorization")))
	if err != nil || token.Kind != store.TokenAccess {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if user.Disabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "user disabled"})
		return
	}
	code, expires, err := s.store.CreatePairingCode(user.ID, 10*time.Minute)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create pairing code"})
		return
	}
	s.store.Audit(user.ID, "pairing.create", "", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"code":       code,
		"expires_at": expires,
		"relay_url":  s.cfg.PublicURL,
	})
}

type agentSharesRequest struct {
	Clients []string `json:"clients"`
}

func (s *Server) handleAgentShares(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	device, err := s.store.VerifyAgent(r.Header.Get("X-Device"), bearer(r.Header.Get("Authorization")))
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	var request agentSharesRequest
	if err := decodeJSON(r, &request, 32<<10); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(request.Clients) > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many clients"})
		return
	}
	names, skipped, err := s.replaceDeviceShares(device, request.Clients, clientIP(r))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update shares"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "clients": names, "skipped": skipped})
}

// replaceDeviceShares validates a client list, replaces the active shares and
// writes audit events for every change. A name that no longer exists is
// skipped: the agent may still have a cached list after a user was deleted.
func (s *Server) replaceDeviceShares(device *store.Device, clients []string, ip string) ([]string, []string, error) {
	ids := make([]string, 0, len(clients))
	names := make([]string, 0, len(clients))
	skipped := make([]string, 0)
	seen := make(map[string]bool)
	for _, name := range clients {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		client, err := s.store.UserByUsername(name)
		if err != nil {
			skipped = append(skipped, name)
			continue
		}
		if client.ID == device.UserID {
			continue
		}
		ids = append(ids, client.ID)
		names = append(names, client.Username)
	}
	before, _ := s.store.ListDeviceShares(device.ID)
	if err := s.store.SetDeviceShares(device.ID, ids, "agent"); err != nil {
		return nil, nil, err
	}
	after, _ := s.store.ListDeviceShares(device.ID)
	activeBefore := map[string]bool{}
	for _, share := range before {
		if share.Active() {
			activeBefore[share.UserID] = true
		}
	}
	for _, share := range after {
		if share.Active() {
			if !activeBefore[share.UserID] {
				s.store.Audit(device.UserID, "device.share.add", share.Username, ip)
			}
		} else if activeBefore[share.UserID] {
			s.store.Audit(device.UserID, "device.share.revoke", share.Username, ip)
		}
	}
	return names, skipped, nil
}

type accessClient struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Active   bool   `json:"active"`
	Shared   bool   `json:"shared"`
}

type accessResponse struct {
	OK         bool           `json:"ok"`
	Owner      string         `json:"owner"`
	Device     string         `json:"device"`
	DeviceName string         `json:"device_name"`
	Clients    []accessClient `json:"clients"`
}

// handleAgentAccess lets the local panel list relay accounts and change who
// can use this device. It is authenticated with the device credentials the
// agent already holds, so no relay panel password is stored on the machine.
func (s *Server) handleAgentAccess(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	device, err := s.store.VerifyAgent(r.Header.Get("X-Device"), bearer(r.Header.Get("Authorization")))
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var request agentSharesRequest
		if err := decodeJSON(r, &request, 32<<10); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if len(request.Clients) > 100 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many clients"})
			return
		}
		if _, _, err := s.replaceDeviceShares(device, request.Clients, clientIP(r)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update shares"})
			return
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	s.writeAgentAccess(w, device)
}

func (s *Server) writeAgentAccess(w http.ResponseWriter, device *store.Device) {
	users, err := s.store.ListUsers()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list users"})
		return
	}
	shares, _ := s.store.ListDeviceShares(device.ID)
	shared := make(map[string]bool, len(shares))
	for _, share := range shares {
		if share.Active() {
			shared[share.UserID] = true
		}
	}
	response := accessResponse{
		OK:         true,
		Owner:      device.Username,
		Device:     device.ID,
		DeviceName: device.Name,
		Clients:    make([]accessClient, 0, len(users)),
	}
	for _, user := range users {
		if user.ID == device.UserID {
			if user.Username != "" {
				response.Owner = user.Username
			}
			continue
		}
		response.Clients = append(response.Clients, accessClient{
			Username: user.Username,
			Role:     user.Role,
			Active:   !user.Disabled,
			Shared:   shared[user.ID],
		})
	}
	slices.SortFunc(response.Clients, func(a, b accessClient) int {
		return strings.Compare(strings.ToLower(a.Username), strings.ToLower(b.Username))
	})
	writeJSON(w, http.StatusOK, response)
}

// ---------------------------------------------------------------- auth API

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type tokenResponse struct {
	OK           bool       `json:"ok"`
	AccessToken  string     `json:"access_token,omitempty"`
	RefreshToken string     `json:"refresh_token,omitempty"`
	ExpiresIn    int64      `json:"expires_in,omitempty"`
	User         *userBrief `json:"user,omitempty"`
	Error        string     `json:"error,omitempty"`
}

type userBrief struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

func (s *Server) requireStore(w http.ResponseWriter) bool {
	if s.store == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "accounts are not configured"})
		return false
	}
	return true
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	ip := clientIP(r)
	if s.blocked(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many attempts"})
		return
	}
	var request loginRequest
	if err := decodeJSON(r, &request, 32<<10); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	user, err := s.store.Authenticate(request.Username, request.Password)
	if err != nil {
		s.fail(ip)
		s.store.Audit("", "auth.login.failed", request.Username, ip)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}
	access, _, err := s.store.CreateToken(user.ID, "", store.TokenAccess, 15*time.Minute, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create token"})
		return
	}
	refresh, _, err := s.store.CreateToken(user.ID, "", store.TokenRefresh, 30*24*time.Hour, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create token"})
		return
	}
	s.store.Audit(user.ID, "auth.login", user.Username, ip)
	writeJSON(w, http.StatusOK, tokenResponse{
		OK:           true,
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    900,
		User:         brief(user),
	})
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var request struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(r, &request, 16<<10); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	access, refresh, user, err := s.store.RotateRefresh(request.RefreshToken, 15*time.Minute, 30*24*time.Hour)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid refresh token"})
		return
	}
	writeJSON(w, http.StatusOK, tokenResponse{
		OK:           true,
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    900,
		User:         brief(user),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	token := bearer(r.Header.Get("Authorization"))
	if token == "" {
		var request struct {
			RefreshToken string `json:"refresh_token"`
		}
		_ = decodeJSON(r, &request, 16<<10)
		token = request.RefreshToken
	}
	if token != "" {
		_ = s.store.RevokeToken(token)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	token, user, _, err := s.store.VerifyToken(bearer(r.Header.Get("Authorization")))
	if err != nil || token.Kind != store.TokenAccess {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	devices, err := s.store.ListAccessibleDevices(user.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list devices"})
		return
	}
	result := make([]map[string]any, 0, len(devices))
	for _, device := range devices {
		if device.Revoked() {
			continue
		}
		online, streams := false, 0
		if sess := s.hub.get(device.ID); sess != nil {
			online = true
			streams = sess.conn.ActiveStreams()
		}
		access := "shared"
		if device.UserID == user.ID {
			access = "owner"
		}
		item := map[string]any{
			"id":           device.ID,
			"name":         device.Name,
			"online":       online,
			"streams":      streams,
			"access":       access,
			"owner":        device.Username,
			"last_seen_at": device.LastSeenAt,
			"local": map[string]string{
				"lmstudio": device.LocalLMStudio,
				"bridge":   device.LocalBridge,
				"plugin":   device.LocalPlugin,
			},
			"e2e_public_key": device.E2EPublicKey,
			"services":       device.Services,
			"agent_version":  device.AgentVersion,
		}
		if access == "owner" {
			shares, _ := s.store.ListDeviceShares(device.ID)
			sharedWith := make([]string, 0, len(shares))
			for _, share := range shares {
				if share.Active() {
					sharedWith = append(sharedWith, share.Username)
				}
			}
			item["shared_with"] = sharedWith
			if device.APIKey != "" {
				item["api_key"] = device.APIKey
			}
			if device.PluginToken != "" {
				item["plugin_token"] = device.PluginToken
			}
		}
		result = append(result, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "devices": result})
}

type enrollRequest struct {
	PairingCode string `json:"pairing_code"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	InstanceID  string `json:"instance_id"`
	Version     string `json:"agent_version"`
	Local       struct {
		LMStudio string `json:"lmstudio"`
		Bridge   string `json:"bridge"`
		Plugin   string `json:"plugin"`
	} `json:"local"`
	E2EPublicKey string `json:"e2e_public_key"`
}

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if !s.cfg.EnrollmentEnabled() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "enrollment is disabled"})
		return
	}
	ip := clientIP(r)
	if s.blocked(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many attempts"})
		return
	}
	var request enrollRequest
	if err := decodeJSON(r, &request, 32<<10); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var user *store.User
	var err error
	if code := strings.TrimSpace(request.PairingCode); code != "" {
		paired, err := s.store.ConsumePairingCode(code)
		if err != nil {
			s.fail(ip)
			s.store.Audit("", "agent.enroll.failed", "pairing code", ip)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or expired pairing code"})
			return
		}
		user = paired
	} else {
		authenticated, err := s.store.Authenticate(request.Username, request.Password)
		if err != nil {
			s.fail(ip)
			s.store.Audit("", "agent.enroll.failed", request.Username, ip)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			return
		}
		user = authenticated
	}
	if user.Disabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "user disabled"})
		return
	}
	if strings.TrimSpace(request.DeviceID) != "" {
		if existing, err := s.store.DeviceByID(strings.TrimSpace(request.DeviceID)); err == nil && existing.UserID != user.ID {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "device is already bound to another client"})
			return
		}
	}
	services := strings.Join([]string{ServiceLMStudio, ServiceBridge, ServicePlugin}, ",")
	var device *store.Device
	var secret string
	if strings.TrimSpace(request.DeviceID) != "" {
		device, secret, err = s.store.ReenrollDevice(
			user.ID,
			strings.TrimSpace(request.DeviceID),
			request.DeviceName,
			strings.TrimSpace(request.InstanceID),
			request.Local.LMStudio,
			request.Local.Bridge,
			request.Local.Plugin,
			request.E2EPublicKey,
			request.Version,
			services,
		)
		if errors.Is(err, store.ErrBound) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "device is already bound to another client"})
			return
		}
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrUnauthorized) {
			device = nil
			secret = ""
			err = nil
		}
	}
	if device == nil {
		device, secret, err = s.store.CreateDevice(
			user.ID,
			request.DeviceName,
			strings.TrimSpace(request.InstanceID),
			request.Local.LMStudio,
			request.Local.Bridge,
			request.Local.Plugin,
			request.E2EPublicKey,
			request.Version,
			services,
			s.cfg.MaxDevicesPerUser,
		)
	}
	if err != nil {
		if errors.Is(err, store.ErrDeviceLimit) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "device limit reached"})
			return
		}
		if errors.Is(err, store.ErrBound) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "server is already bound to another client"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create device"})
		return
	}
	s.store.Audit(user.ID, "agent.enroll", device.ID, ip)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"device_id":    device.ID,
		"agent_secret": secret,
		"relay_url":    s.tunnelURL(),
	})
}

func (s *Server) tunnelURL() string {
	public := strings.TrimRight(s.cfg.PublicURL, "/")
	if public == "" {
		return ""
	}
	public = strings.Replace(public, "https://", "wss://", 1)
	public = strings.Replace(public, "http://", "ws://", 1)
	return public + "/_tunnel"
}

func brief(user *store.User) *userBrief {
	return &userBrief{ID: user.ID, Username: user.Username, Role: user.Role}
}

func decodeJSON(r *http.Request, target any, limit int64) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return errors.New("request body too large")
	}
	if len(data) == 0 {
		return errors.New("empty request body")
	}
	return json.Unmarshal(data, target)
}

func clientIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		return strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) blocked(ip string) bool {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	window, ok := s.loginLimits[ip]
	if !ok {
		return false
	}
	if time.Now().After(window.until) {
		delete(s.loginLimits, ip)
		return false
	}
	return window.count >= 8
}

func (s *Server) fail(ip string) {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	window := s.loginLimits[ip]
	window.count++
	window.until = time.Now().Add(time.Minute)
	s.loginLimits[ip] = window
}

func (s *Server) copyRequestBody(r *http.Request, stream *tunnel.Stream) {
	defer func() { _ = stream.CloseWrite() }()
	if r.ContentLength == 0 {
		return
	}
	buf := make([]byte, protocol.MaxDataPayload)
	for {
		n, err := r.Body.Read(buf)
		if n > 0 {
			if _, writeErr := stream.Write(buf[:n]); writeErr != nil {
				return
			}
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			stream.Reset("request body read failed")
			return
		}
	}
}

func flush(w http.ResponseWriter) {
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func bearer(value string) string {
	const prefix = "Bearer "
	if len(value) >= len(prefix) && strings.EqualFold(value[:len(prefix)], prefix) {
		return strings.TrimSpace(value[len(prefix):])
	}
	return ""
}

func secureEqual(got, want string) bool {
	if got == "" || want == "" || len(got) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		body = []byte(`{"error":"internal"}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

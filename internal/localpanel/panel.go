// Package localpanel serves the loopback-only control panel of the relay
// agent: connection status, relay access list, local models and enrollment.
package localpanel

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/agent"
)

//go:embed static/index.html static/app.css static/app.js
var assets embed.FS

const (
	panelTimeout    = 20 * time.Second
	probeTimeout    = 2500 * time.Millisecond
	maxPanelBody    = 1 << 20
	jobRetention    = time.Hour
	maxLoadedResult = 1 << 20
)

// Server is the local control panel. It never listens on a public interface.
type Server struct {
	agent      *agent.Agent
	configPath string
	log        *slog.Logger
	token      string
	client     *http.Client
	jobs       *jobStore
	started    time.Time

	updateMu  sync.Mutex
	update    updateState
	release   releaseAsset
	execPath  string
	stateDir  string
	installFn func(newPath, exe string) error
	restartFn func(newPath, exe string)
	updateAPI string
}

// New builds the panel around a running agent.
func New(runner *agent.Agent, configPath string, logger *slog.Logger) (*Server, error) {
	if logger == nil {
		logger = slog.Default()
	}
	token := make([]byte, 24)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	cfg := runner.Config()
	client, err := relayClient(cfg.CAFile)
	if err != nil {
		return nil, err
	}
	server := &Server{
		agent:      runner,
		configPath: configPath,
		log:        logger,
		token:      hex.EncodeToString(token),
		client:     client,
		jobs:       newJobs(),
		started:    time.Now(),
	}
	server.execPath, _ = os.Executable()
	if configPath != "" {
		server.stateDir = filepath.Dir(configPath)
	}
	server.updateAPI = "https://api.github.com/repos/" + updateRepo + "/releases/latest"
	server.installFn = installUpdateBinary
	server.restartFn = restartAgent
	server.loadMarker()
	return server, nil
}

// Run serves the panel on addr until ctx is cancelled. Only loopback addresses
// are accepted: remote access stays on the relay.
func (s *Server) Run(ctx context.Context, addr string) error {
	if err := checkLoopback(addr); err != nil {
		return err
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	s.log.Info("local panel", "url", "http://"+addr+"/")
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("localpanel: %w", err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("localpanel: %q is not a loopback address", addr)
	}
	return nil
}

// Handler exposes the panel for tests and for mounting next to the agent.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/app.css", asset("static/app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("/app.js", asset("static/app.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/access", s.handleAccess)
	mux.HandleFunc("/api/enroll", s.handleEnroll)
	mux.HandleFunc("/api/reconnect", s.handleReconnect)
	mux.HandleFunc("/api/update", s.handleUpdateStatus)
	mux.HandleFunc("/api/update/check", s.handleUpdateCheck)
	mux.HandleFunc("/api/update/apply", s.handleAgentUpdate)
	mux.HandleFunc("/api/models", s.handleModels)
	mux.HandleFunc("/api/models/load", s.handleLoad)
	mux.HandleFunc("/api/models/unload", s.handleUnload)
	mux.HandleFunc("/api/models/estimate", s.handleEstimate)
	mux.HandleFunc("/api/jobs/", s.handleJob)
	return s.security(mux)
}

func asset(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		data, err := assets.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(data)
	}
}

// security rejects non-loopback Host headers (DNS rebinding), requires a
// double-submit token for writes and forbids framing and external resources.
func (s *Server) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			http.Error(w, "loopback only", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Panel-Token") != s.token {
				writeError(w, http.StatusForbidden, "invalid panel token")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && !loopbackOrigin(origin) {
				writeError(w, http.StatusForbidden, "invalid origin")
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self'; "+
				"connect-src 'self'; img-src 'self' data:; base-uri 'none'; "+
				"form-action 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func loopbackOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "lb_panel",
		Value:    s.token,
		Path:     "/",
		SameSite: http.SameSiteStrictMode,
	})
	data, err := assets.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "panel assets are missing", http.StatusInternalServerError)
		return
	}
	data = bytes.ReplaceAll(data, []byte("{{PANEL_TOKEN}}"), []byte(s.token))
	data = bytes.ReplaceAll(data, []byte("{{VERSION}}"), []byte(agent.Version))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

// ------------------------------------------------------------------ status

type serviceHealth struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

type statusResponse struct {
	Version        string          `json:"version"`
	Relay          string          `json:"relay"`
	DeviceID       string          `json:"device_id"`
	Fingerprint    string          `json:"fingerprint"`
	PublicKey      string          `json:"public_key"`
	Connected      bool            `json:"connected"`
	ConnectedSince time.Time       `json:"connected_since"`
	LastRequest    time.Time       `json:"last_request"`
	LastError      string          `json:"last_error,omitempty"`
	Requests       uint64          `json:"requests"`
	E2ERequests    uint64          `json:"e2e_requests"`
	Rejected       uint64          `json:"rejected"`
	UptimeSeconds  int64           `json:"uptime_seconds"`
	Services       []serviceHealth `json:"services"`
	E2EEnforced    bool            `json:"e2e_enforced"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	cfg := s.agent.Config()
	status := s.agent.Status()
	response := statusResponse{
		Version:        agent.Version,
		Relay:          cfg.RelayURL,
		DeviceID:       cfg.DeviceID,
		Fingerprint:    s.agent.Fingerprint(),
		PublicKey:      s.agent.PublicKey(),
		Connected:      status.Connected,
		ConnectedSince: status.ConnectedSince,
		LastRequest:    status.LastRequest,
		LastError:      status.LastError,
		Requests:       status.Requests,
		E2ERequests:    status.E2ERequests,
		Rejected:       status.Rejected,
		UptimeSeconds:  int64(time.Since(s.started).Seconds()),
		E2EEnforced:    true,
	}
	response.Services = s.probeServices(cfg)
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) probeServices(cfg agent.Config) []serviceHealth {
	lmToken := strings.TrimSpace(cfg.LMStudioToken)
	pluginToken := s.pluginToken(cfg)
	probes := []struct {
		name string
		url  string
		path string
		auth string
	}{
		{"LM Studio", cfg.Services["lmstudio"], "/v1/models", lmToken},
		{"Мостик", cfg.Services["bridge"], "/health", pluginToken},
		{"Плагин", cfg.Services["plugin"], "/api/status", pluginToken},
	}
	out := make([]serviceHealth, len(probes))
	var wg sync.WaitGroup
	for i, probe := range probes {
		wg.Add(1)
		go func(i int, name, base, path, token string) {
			defer wg.Done()
			health := serviceHealth{Name: name, URL: strings.TrimRight(base, "/")}
			if strings.TrimSpace(base) == "" {
				health.Error = "адрес не задан"
				out[i] = health
				return
			}
			started := time.Now()
			err := s.getHealth(base, path, token)
			health.LatencyMS = time.Since(started).Milliseconds()
			health.OK = err == nil
			if err != nil {
				health.Error = err.Error()
			}
			out[i] = health
		}(i, probe.name, probe.url, probe.path, probe.auth)
	}
	wg.Wait()
	return out
}

func (s *Server) getHealth(base, path, token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path, nil)
	if err != nil {
		return err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return errors.New("нужен токен: " + response.Status)
	}
	if response.StatusCode >= 400 {
		return errors.New(response.Status)
	}
	return nil
}

// ------------------------------------------------------------------ access

func (s *Server) handleAccess(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	cfg := s.agent.Config()
	var body io.Reader
	if r.Method == http.MethodPut {
		var request struct {
			Clients []string `json:"clients"`
		}
		if err := decodeBody(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(request.Clients) > 100 {
			writeError(w, http.StatusBadRequest, "слишком много клиентов")
			return
		}
		payload, _ := json.Marshal(map[string]any{"clients": request.Clients})
		body = bytes.NewReader(payload)
	}
	status, data, err := s.relayRequest(r.Context(), cfg, r.Method, "/api/agent/access", body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "relay недоступен: "+err.Error())
		return
	}
	if status != http.StatusOK {
		writeError(w, status, relayError(data))
		return
	}
	if r.Method == http.MethodPut {
		var result struct {
			Clients []string `json:"clients"`
		}
		if err := json.Unmarshal(data, &result); err == nil {
			if err := s.writeSharingFile(cfg, result.Clients); err != nil {
				s.log.Warn("could not update sharing file", "error", err)
			}
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) relayRequest(ctx context.Context, cfg agent.Config, method, path string, body io.Reader) (int, []byte, error) {
	base, err := relayHTTPBase(cfg.RelayURL)
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, panelTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("X-Device", cfg.DeviceID)
	request.Header.Set("Authorization", "Bearer "+cfg.AgentSecret)
	request.Header.Set("User-Agent", "lm-relay-agent/"+agent.Version)
	response, err := s.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPanelBody))
	if err != nil {
		return 0, nil, err
	}
	return response.StatusCode, data, nil
}

func relayHTTPBase(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	switch parsed.Scheme {
	case "wss", "https":
		parsed.Scheme = "https"
	case "ws", "http":
		parsed.Scheme = "http"
	default:
		return "", fmt.Errorf("unexpected relay scheme %q", parsed.Scheme)
	}
	parsed.Path = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	if parsed.Host == "" {
		return "", errors.New("relay URL has no host")
	}
	return parsed.String(), nil
}

func relayError(data []byte) string {
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &payload); err == nil && payload.Error != "" {
		return payload.Error
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "relay вернул ошибку"
	}
	return text
}

// writeSharingFile merges the relay access list into the plugin config. The
// plugin writes the same file, so unknown keys and the `clients` list are
// preserved and the replacement is atomic.
func (s *Server) writeSharingFile(cfg agent.Config, clients []string) error {
	path := strings.TrimSpace(cfg.SharingFile)
	if path == "" {
		return nil
	}
	document := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, &document); err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	document["relaySharing"] = clients
	payload, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".relay-sharing-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.Write(append(payload, '\n')); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// ---------------------------------------------------------------- connector

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Relay string `json:"relay"`
		Code  string `json:"code"`
	}
	if err := decodeBody(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	code := strings.TrimSpace(request.Code)
	if code == "" {
		writeError(w, http.StatusBadRequest, "введите одноразовый код из приложения")
		return
	}
	if strings.TrimSpace(s.configPath) == "" {
		writeError(w, http.StatusBadRequest, "агенту не передан путь к конфигу")
		return
	}
	cfg := s.agent.Config()
	relayURL := strings.TrimSpace(request.Relay)
	if relayURL == "" {
		relayURL = cfg.RelayURL
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	enrolled, err := agent.Enroll(ctx, agent.EnrollOptions{
		RelayURL:    relayURL,
		PairingCode: code,
		ConfigPath:  s.configPath,
		CAFile:      cfg.CAFile,
	}, s.log)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.agent.Reload(s.configPath); err != nil {
		writeError(w, http.StatusInternalServerError, "конфиг сохранён, но не применён: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"device_id": enrolled.DeviceID,
		"relay":     enrolled.RelayURL,
	})
}

func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.agent.Reconnect()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ------------------------------------------------------------------ models

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	cfg := s.agent.Config()
	response := map[string]any{}
	models, err := s.lmStudioModels(cfg)
	if err != nil {
		response["lmstudio_error"] = err.Error()
	} else {
		response["models"] = models
	}
	if running, err := s.bridgeCall(cfg, http.MethodGet, "/ps", nil, probeTimeout); err != nil {
		response["bridge_error"] = err.Error()
	} else {
		response["running"] = running
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) lmStudioModels(cfg agent.Config) (json.RawMessage, error) {
	base := strings.TrimRight(cfg.Services["lmstudio"], "/")
	if base == "" {
		return nil, errors.New("адрес LM Studio не задан")
	}
	token := strings.TrimSpace(cfg.LMStudioToken)
	for _, path := range []string{"/api/v1/models", "/v1/models"} {
		status, data, err := s.localCall(base, path, http.MethodGet, token, nil, probeTimeout)
		if err != nil {
			return nil, err
		}
		if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			continue
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("LM Studio ответил %d", status)
		}
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(data, &payload); err != nil {
			return nil, err
		}
		if raw, ok := payload["models"]; ok {
			return raw, nil
		}
		return nil, errors.New("в ответе нет списка моделей")
	}
	return nil, errors.New("LM Studio не отдаёт список моделей")
}

func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Model         string `json:"model"`
		ContextLength int    `json:"context_length"`
		GPU           any    `json:"gpu"`
		TTL           int    `json:"ttl"`
	}
	if err := decodeBody(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(request.Model) == "" {
		writeError(w, http.StatusBadRequest, "выберите модель")
		return
	}
	payload := map[string]any{"model": strings.TrimSpace(request.Model)}
	if request.ContextLength > 0 {
		payload["context_length"] = request.ContextLength
	}
	if request.GPU != nil && request.GPU != "" {
		payload["gpu"] = request.GPU
	}
	if request.TTL > 0 {
		payload["ttl"] = request.TTL
	}
	cfg := s.agent.Config()
	id := s.jobs.start("load", func(ctx context.Context) (any, error) {
		data, err := s.bridgeCallCtx(ctx, cfg, http.MethodPost, "/load", payload, 0)
		if err != nil {
			return nil, err
		}
		return data, nil
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job": id})
}

func (s *Server) handleUnload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Model      string `json:"model"`
		InstanceID string `json:"instance_id"`
		All        bool   `json:"all"`
	}
	if err := decodeBody(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := s.agent.Config()
	if request.InstanceID != "" && request.Model == "" {
		base := strings.TrimRight(cfg.Services["lmstudio"], "/")
		payload := map[string]any{"instance_id": request.InstanceID}
		status, _, err := s.localCall(base, "/api/v1/models/unload", http.MethodPost,
			strings.TrimSpace(cfg.LMStudioToken), payload, 2*time.Minute)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		if status != http.StatusOK {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("LM Studio ответил %d", status))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	payload := map[string]any{}
	if request.All {
		payload["all"] = true
	} else if request.Model != "" {
		payload["model"] = request.Model
	} else {
		writeError(w, http.StatusBadRequest, "укажите модель")
		return
	}
	id := s.jobs.start("unload", func(ctx context.Context) (any, error) {
		return s.bridgeCallCtx(ctx, cfg, http.MethodPost, "/unload", payload, 0)
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job": id})
}

func (s *Server) handleEstimate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request map[string]any
	if err := decodeBody(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := s.agent.Config()
	data, err := s.bridgeCallCtx(r.Context(), cfg, http.MethodPost, "/estimate", request, 3*time.Minute)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
	job, ok := s.jobs.get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "задание не найдено")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) pluginToken(cfg agent.Config) string {
	path := strings.TrimSpace(cfg.PluginTokenFile)
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (s *Server) localCall(base, path, method, token string, payload any, timeout time.Duration) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.localCallCtx(ctx, base, path, method, token, payload)
}

func (s *Server) localCallCtx(ctx context.Context, base, path, method, token string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxLoadedResult))
	if err != nil {
		return 0, nil, err
	}
	if response.StatusCode >= 400 {
		message := strings.TrimSpace(string(data))
		if message == "" {
			message = response.Status
		}
		return response.StatusCode, data, errors.New("мостик ответил: " + message)
	}
	return response.StatusCode, data, nil
}

func (s *Server) bridgeCall(cfg agent.Config, method, path string, payload any, timeout time.Duration) (json.RawMessage, error) {
	return s.bridgeCallCtx(context.Background(), cfg, method, path, payload, timeout)
}

func (s *Server) bridgeCallCtx(ctx context.Context, cfg agent.Config, method, path string, payload any, timeout time.Duration) (json.RawMessage, error) {
	base := strings.TrimRight(cfg.Services["bridge"], "/")
	if base == "" {
		return nil, errors.New("мостик не настроен")
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	token := s.pluginToken(cfg)
	status, data, err := s.localCallCtx(ctx, base, path, method, token, payload)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("мостик ответил %d", status)
	}
	return json.RawMessage(data), nil
}

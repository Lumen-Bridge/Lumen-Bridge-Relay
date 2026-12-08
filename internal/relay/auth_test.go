package relay_test

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/lumen-bridge/lumen-bridge-relay/internal/store"
)

func newStoredRelay(t *testing.T) (*store.Store, *httptest.Server, *store.User, *store.Device) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	admin, _, err := st.CreateUser("admin", "admin-password-123", store.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	user, _, err := st.CreateUser("alice", "alice-password-123", store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := st.CreateDevice(user.ID, "Alice PC", "instance-1", "http://192.168.1.10:1234", "", "", "", "0.3.0", "lmstudio,bridge,plugin", 5)
	if err != nil {
		t.Fatal(err)
	}
	_ = admin
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	enabled := true
	cfg := relay.Config{
		Listen:            "127.0.0.1:0",
		ResponseTimeout:   "5s",
		MaxStreams:        8,
		RatePerSecond:     1000,
		RateBurst:         1000,
		AllowEnrollment:   &enabled,
		MaxDevicesPerUser: 5,
	}
	srv, err := relay.NewWithStore(cfg, st, logger)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(httpServer.Close)
	return st, httpServer, user, device
}

func postJSON(t *testing.T, client *http.Client, url string, payload any, token string) (*http.Response, []byte) {
	t.Helper()
	body, _ := json.Marshal(payload)
	request, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	return response, data
}

func TestAccountLoginDevicesAndProxyAuth(t *testing.T) {
	_, server, _, device := newStoredRelay(t)
	client := &http.Client{Timeout: 10 * time.Second}

	response, _ := postJSON(t, client, server.URL+"/api/auth/login", map[string]string{
		"username": "alice",
		"password": "wrong",
	}, "")
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d", response.StatusCode)
	}

	response, body := postJSON(t, client, server.URL+"/api/auth/login", map[string]string{
		"username": "alice",
		"password": "alice-password-123",
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d %s", response.StatusCode, body)
	}
	var login struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(body, &login); err != nil {
		t.Fatal(err)
	}
	if login.AccessToken == "" || login.RefreshToken == "" {
		t.Fatalf("incomplete login: %s", body)
	}

	request, _ := http.NewRequest(http.MethodGet, server.URL+"/api/auth/devices", nil)
	request.Header.Set("Authorization", "Bearer "+login.AccessToken)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !bytes.Contains(data, []byte(device.ID)) {
		t.Fatalf("devices = %d %s", response.StatusCode, data)
	}

	// The relay status endpoint proves the access token and ownership without
	// needing an agent connection.
	request, _ = http.NewRequest(http.MethodGet, server.URL+"/d/"+device.ID+"/_relay/status", nil)
	request.Header.Set("X-Relay-Token", login.AccessToken)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !bytes.Contains(data, []byte(`"online":false`)) {
		t.Fatalf("status = %d %s", response.StatusCode, data)
	}

	request, _ = http.NewRequest(http.MethodGet, server.URL+"/d/"+device.ID+"/_relay/status", nil)
	request.Header.Set("X-Relay-Token", "bad-token")
	response, _ = client.Do(request)
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d", response.StatusCode)
	}

	// Refresh rotates the pair and keeps access working.
	response, body = postJSON(t, client, server.URL+"/api/auth/refresh", map[string]string{
		"refresh_token": login.RefreshToken,
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("refresh = %d %s", response.StatusCode, body)
	}
	var refreshed struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(body, &refreshed)
	request, _ = http.NewRequest(http.MethodGet, server.URL+"/d/"+device.ID+"/_relay/status", nil)
	request.Header.Set("X-Relay-Token", refreshed.AccessToken)
	response, _ = client.Do(request)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("refreshed token status = %d", response.StatusCode)
	}
}

func TestEnrollmentCreatesDevice(t *testing.T) {
	st, server, user, legacyDevice := newStoredRelay(t)
	client := &http.Client{Timeout: 10 * time.Second}
	response, body := postJSON(t, client, server.URL+"/api/agent/enroll", map[string]any{
		"username":      "alice",
		"password":      "alice-password-123",
		"device_name":   "Laptop",
		"instance_id":   "laptop-instance",
		"agent_version": "0.3.0",
		"local": map[string]string{
			"lmstudio": "http://192.168.1.11:1234",
			"bridge":   "http://192.168.1.11:1235",
			"plugin":   "http://192.168.1.11:1236",
		},
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("enroll = %d %s", response.StatusCode, body)
	}
	var result struct {
		DeviceID    string `json:"device_id"`
		AgentSecret string `json:"agent_secret"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if result.DeviceID == "" || result.AgentSecret == "" {
		t.Fatalf("incomplete enroll: %s", body)
	}
	device, err := st.DeviceByID(result.DeviceID)
	if err != nil || device.UserID != user.ID || device.LocalLMStudio != "http://192.168.1.11:1234" {
		t.Fatalf("enrolled device: %v %+v", err, device)
	}
	if _, err := st.VerifyAgent(result.DeviceID, result.AgentSecret); err != nil {
		t.Fatalf("enrolled secret: %v", err)
	}

	// Re-enrolling the same instance rotates the same record.
	response, body = postJSON(t, client, server.URL+"/api/agent/enroll", map[string]any{
		"username":    "alice",
		"password":    "alice-password-123",
		"device_name": "Laptop 2",
		"instance_id": "laptop-instance",
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("re-enroll = %d %s", response.StatusCode, body)
	}
	var second struct {
		DeviceID string `json:"device_id"`
	}
	_ = json.Unmarshal(body, &second)
	if second.DeviceID != result.DeviceID {
		t.Fatalf("re-enroll created a duplicate: %s vs %s", second.DeviceID, result.DeviceID)
	}

	// An agent that still has the old device_id (relay.json migration) keeps
	// its identity and token instead of creating a new device.
	response, body = postJSON(t, client, server.URL+"/api/agent/enroll", map[string]any{
		"username":    "alice",
		"password":    "alice-password-123",
		"device_id":   legacyDevice.ID,
		"device_name": "Legacy PC",
		"instance_id": "legacy-instance",
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("legacy re-enroll = %d %s", response.StatusCode, body)
	}
	var legacy struct {
		DeviceID string `json:"device_id"`
	}
	_ = json.Unmarshal(body, &legacy)
	if legacy.DeviceID != legacyDevice.ID {
		t.Fatalf("legacy device id changed: %s vs %s", legacy.DeviceID, legacyDevice.ID)
	}
}

func TestStoredAgentTunnelAndProxy(t *testing.T) {
	st, server, _, device := newStoredRelay(t)
	secret, err := st.RotateAgentSecret(device.ID)
	if err != nil {
		t.Fatal(err)
	}

	lm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"models":[{"id":"stored-model"}]}`)
	}))
	t.Cleanup(lm.Close)
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"lms":"test"}`)
	}))
	t.Cleanup(bridge.Close)
	plugin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"version":"test"}`)
	}))
	t.Cleanup(plugin.Close)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	agentConfig := agent.Config{
		RelayURL:    "ws" + strings.TrimPrefix(server.URL, "http") + "/_tunnel",
		DeviceID:    device.ID,
		AgentSecret: secret,
		Services: map[string]string{
			"lmstudio": lm.URL,
			"bridge":   bridge.URL,
			"plugin":   plugin.URL,
		},
		IdentityFile: filepath.Join(t.TempDir(), "identity.json"),
	}
	runner, err := agent.New(agentConfig, logger)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = runner.Run(ctx) }()

	client := &http.Client{Timeout: 10 * time.Second}
	response, body := postJSON(t, client, server.URL+"/api/auth/login", map[string]string{
		"username": "alice",
		"password": "alice-password-123",
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d %s", response.StatusCode, body)
	}
	var login struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(body, &login)

	deadline := time.Now().Add(5 * time.Second)
	key, err := e2e.ParsePublicKey(runner.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	for {
		if runner.Status().Connected {
			status, data, err := e2eCall(
				t,
				client,
				server.URL,
				device.ID,
				login.AccessToken,
				http.MethodGet,
				"/v1/models",
				nil,
				protocol.ServiceLMStudio,
				key,
				nil,
			)
			if err == nil && status == http.StatusOK && bytes.Contains(data, []byte("stored-model")) {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent did not proxy the request")
		}
		time.Sleep(30 * time.Millisecond)
	}

	list, err := st.ListDevices(device.UserID)
	if err != nil || len(list) == 0 || list[0].LastSeenAt == 0 {
		t.Fatalf("agent metadata not stored: %v %+v", err, list)
	}
}

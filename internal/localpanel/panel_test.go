package localpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/agent"
)

func testPanel(t *testing.T) *Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner, err := agent.New(agent.Config{
		RelayURL:     "ws://127.0.0.1:1/_tunnel",
		DeviceID:     "test-device",
		AgentSecret:  "0123456789abcdef0123456789abcdef",
		IdentityFile: filepath.Join(t.TempDir(), "identity.json"),
	}, logger)
	if err != nil {
		t.Fatal(err)
	}
	panel, err := New(runner, filepath.Join(t.TempDir(), "relay-agent.json"), logger)
	if err != nil {
		t.Fatal(err)
	}
	return panel
}

func panelRequest(t *testing.T, handler http.Handler, method, path string, body io.Reader, token string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, body)
	request.Host = "127.0.0.1:8798"
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("X-Panel-Token", token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestOnlyLoopbackIsAccepted(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8798":    true,
		"localhost:8798":    true,
		"[::1]:8798":        true,
		"0.0.0.0:8798":      false,
		"192.168.0.10:8798": false,
		"example.com:8798":  false,
	}
	for address, allowed := range cases {
		err := checkLoopback(address)
		if allowed && err != nil {
			t.Fatalf("%s: %v", address, err)
		}
		if !allowed && err == nil {
			t.Fatalf("%s must be rejected", address)
		}
		if got := loopbackHost(address); got != allowed {
			t.Fatalf("loopbackHost(%q) = %v", address, got)
		}
	}
}

func TestIndexServesPanelWithSecurityHeaders(t *testing.T) {
	panel := testPanel(t)
	recorder := panelRequest(t, panel.Handler(), http.MethodGet, "/", nil, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("index = %d", recorder.Code)
	}
	if body := recorder.Body.String(); !strings.Contains(body, "Панель Lumen Bridge") {
		t.Fatalf("unexpected index: %s", body)
	}
	if !strings.Contains(recorder.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("missing CSP: %v", recorder.Header())
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "lb_panel" || cookies[0].Value != panel.token {
		t.Fatalf("panel cookie missing: %+v", cookies)
	}
}

func TestRebindingHostIsRejected(t *testing.T) {
	panel := testPanel(t)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Host = "attacker.example:8798"
	recorder := httptest.NewRecorder()
	panel.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("foreign host = %d", recorder.Code)
	}
}

func TestWritesRequireToken(t *testing.T) {
	panel := testPanel(t)
	recorder := panelRequest(t, panel.Handler(), http.MethodPost, "/api/reconnect", strings.NewReader("{}"), "")
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("write without token = %d", recorder.Code)
	}
	recorder = panelRequest(t, panel.Handler(), http.MethodPost, "/api/reconnect", strings.NewReader("{}"), panel.token)
	if recorder.Code != http.StatusOK {
		t.Fatalf("write with token = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestStatusReportsEnforcedE2E(t *testing.T) {
	panel := testPanel(t)
	recorder := panelRequest(t, panel.Handler(), http.MethodGet, "/api/status", nil, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d %s", recorder.Code, recorder.Body.String())
	}
	var status statusResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.E2EEnforced || status.DeviceID != "test-device" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.Fingerprint == "" || status.PublicKey == "" {
		t.Fatalf("identity missing: %+v", status)
	}
	if status.Relay != "ws://127.0.0.1:1/_tunnel" {
		t.Fatalf("relay = %q", status.Relay)
	}
	if len(status.Services) != 3 {
		t.Fatalf("services = %+v", status.Services)
	}
}

func TestSharingFileKeepsForeignKeys(t *testing.T) {
	panel := testPanel(t)
	path := filepath.Join(t.TempDir(), "lm-computer", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := `{"clients":["local"],"theme":"dark"}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := panel.writeSharingFile(agent.Config{SharingFile: path}, []string{"bob", "carol"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	clients, ok := document["relaySharing"].([]any)
	if !ok || len(clients) != 2 || clients[0] != "bob" || clients[1] != "carol" {
		t.Fatalf("shares: %s", data)
	}
	if document["theme"] != "dark" {
		t.Fatalf("foreign key lost: %s", data)
	}
	if local, ok := document["clients"].([]any); !ok || len(local) != 1 || local[0] != "local" {
		t.Fatalf("plugin clients lost: %s", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
}

func TestJobStoreCompletes(t *testing.T) {
	jobs := newJobs()
	id := jobs.start("test", func(ctx context.Context) (any, error) {
		return map[string]string{"ok": "yes"}, nil
	})
	deadline := time.Now().Add(2 * time.Second)
	for {
		job, ok := jobs.get(id)
		if !ok {
			t.Fatal("job disappeared")
		}
		if job.Done {
			if !bytes.Contains(job.Result, []byte(`"ok":"yes"`)) {
				t.Fatalf("result = %s", job.Result)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEnrollValidatesCode(t *testing.T) {
	panel := testPanel(t)
	recorder := panelRequest(t, panel.Handler(), http.MethodPost, "/api/enroll", strings.NewReader(`{"code":""}`), panel.token)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("empty code = %d", recorder.Code)
	}
	recorder = panelRequest(t, panel.Handler(), http.MethodPost, "/api/enroll", strings.NewReader(`{"code":"K7M4-P9QX"}`), panel.token)
	if recorder.Code == http.StatusOK {
		t.Fatal("enrollment without a relay must fail")
	}
}

func TestRelayHTTPBase(t *testing.T) {
	base, err := relayHTTPBase("wss://lm.example.com/_tunnel")
	if err != nil || base != "https://lm.example.com" {
		t.Fatalf("base = %q, %v", base, err)
	}
	if _, err := relayHTTPBase("ftp://example.com"); err == nil {
		t.Fatal("unsupported scheme accepted")
	}
}

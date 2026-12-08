package localpanel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

func TestAgentSelfUpdateReplacesBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "lm-relay-agent")
	if err := os.WriteFile(exe, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	newBinary := []byte("new-binary-" + agent.Version)
	assetName := fmt.Sprintf("lm-relay-agent-9.9.9-%s-%s", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		assetName += ".exe"
	}
	sum := sha256.Sum256(newBinary)
	sums := hex.EncodeToString(sum[:]) + "  " + assetName + "\n"

	var release *httptest.Server
	release = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[{"name":%q,"browser_download_url":"%s/asset"},{"name":"SHA256SUMS","browser_download_url":"%s/sums"}]}`,
				assetName, release.URL, release.URL)
		case "/asset":
			_, _ = w.Write(newBinary)
		case "/sums":
			_, _ = w.Write([]byte(sums))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(release.Close)

	panel := testPanel(t)
	panel.execPath = exe
	panel.updateAPI = release.URL + "/releases/latest"
	panel.installFn = func(newPath, target string) error {
		return os.Rename(newPath, target)
	}
	restarted := make(chan struct{}, 1)
	panel.restartFn = func(string, string) {
		select {
		case restarted <- struct{}{}:
		default:
		}
	}

	handler := panel.Handler()
	recorder := panelRequest(t, handler, http.MethodPost, "/api/update/check", strings.NewReader("{}"), panel.token)
	if recorder.Code != http.StatusOK {
		t.Fatalf("check = %d %s", recorder.Code, recorder.Body.String())
	}
	var status updateState
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Available || status.Latest != "9.9.9" {
		t.Fatalf("unexpected check: %+v", status)
	}

	recorder = panelRequest(t, handler, http.MethodPost, "/api/update/apply", strings.NewReader("{}"), panel.token)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("apply = %d %s", recorder.Code, recorder.Body.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		recorder = panelRequest(t, handler, http.MethodGet, "/api/update", nil, "")
		if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if status.Phase == "restarting" || status.Phase == "done" {
			break
		}
		if status.Phase == "error" {
			t.Fatalf("update failed: %s", status.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("update did not finish: %+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, newBinary) {
		t.Fatalf("binary not replaced: %q", data)
	}
	select {
	case <-restarted:
	case <-time.After(time.Second):
		t.Fatal("restart was not requested")
	}
	if _, err := os.Stat(exe + ".bak-" + agent.Version); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if _, err := os.Stat(panel.markerPath()); err != nil {
		t.Fatalf("marker missing: %v", err)
	}
}

func TestAgentUpdateRejectsCurrentVersion(t *testing.T) {
	assetName := fmt.Sprintf("lm-relay-agent-%s-%s-%s", agent.Version, runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		assetName += ".exe"
	}
	var release *httptest.Server
	release = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v0.0.1","assets":[{"name":%q,"browser_download_url":"%s/asset"},{"name":"SHA256SUMS","browser_download_url":"%s/sums"}]}`,
			assetName, release.URL, release.URL)
	}))
	t.Cleanup(release.Close)

	panel := testPanel(t)
	panel.updateAPI = release.URL + "/releases/latest"
	panel.installFn = func(string, string) error { return nil }
	panel.restartFn = func(string, string) {}

	recorder := panelRequest(t, panel.Handler(), http.MethodPost, "/api/update/apply", strings.NewReader("{}"), panel.token)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("apply current = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.7.2", "0.7.1", 1},
		{"0.7.1", "0.7.1", 0},
		{"0.7.0", "0.7.1", -1},
		{"1.0.0", "0.9.9", 1},
	}
	for _, test := range cases {
		if got := compareVersions(test.a, test.b); got != test.want {
			t.Fatalf("compare(%s,%s) = %d", test.a, test.b, got)
		}
	}
}

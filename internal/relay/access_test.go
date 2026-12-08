package relay_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/relay"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/store"
)

func newAccessFixture(t *testing.T) (*store.Store, *httptest.Server, string, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, _, err := st.CreateUser("admin", "admin-password-123", store.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	owner, _, err := st.CreateUser("alice", "alice-password-123", store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateUser("bob", "bob-password-123", store.RoleUser); err != nil {
		t.Fatal(err)
	}
	device, secret, err := st.CreateDevice(owner.ID, "Alice PC", "instance-access", "http://192.168.1.10:1234", "", "", "", "0.5.0", "lmstudio,bridge,plugin", 5)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	enabled := true
	srv, err := relay.NewWithStore(relay.Config{
		Listen:            "127.0.0.1:0",
		ResponseTimeout:   "5s",
		MaxStreams:        8,
		RatePerSecond:     1000,
		RateBurst:         1000,
		AllowEnrollment:   &enabled,
		MaxDevicesPerUser: 5,
	}, st, logger)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(srv.Handler())
	t.Cleanup(server.Close)
	return st, server, device.ID, secret
}

func agentAccess(t *testing.T, client *http.Client, url, device, secret, method string, payload any) (*http.Response, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		data, _ := json.Marshal(payload)
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, url+"/api/agent/access", body)
	if err != nil {
		t.Fatal(err)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("X-Device", device)
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	return response, data
}

type accessBody struct {
	OK      bool   `json:"ok"`
	Owner   string `json:"owner"`
	Device  string `json:"device"`
	Clients []struct {
		Username string `json:"username"`
		Role     string `json:"role"`
		Active   bool   `json:"active"`
		Shared   bool   `json:"shared"`
	} `json:"clients"`
}

func decodeAccess(t *testing.T, data []byte) accessBody {
	t.Helper()
	var body accessBody
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("access body: %v %s", err, data)
	}
	return body
}

func sharedByName(body accessBody, name string) (bool, bool) {
	for _, client := range body.Clients {
		if client.Username == name {
			return client.Shared, true
		}
	}
	return false, false
}

func TestAgentAccessRequiresDeviceCredentials(t *testing.T) {
	_, server, _, _ := newAccessFixture(t)
	client := &http.Client{Timeout: 10 * time.Second}

	response, _ := agentAccess(t, client, server.URL, "", "", http.MethodGet, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing credentials = %d", response.StatusCode)
	}
	response, _ = agentAccess(t, client, server.URL, "unknown", "secret", http.MethodGet, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown device = %d", response.StatusCode)
	}
}

func TestAgentAccessListsOwnerAndClients(t *testing.T) {
	_, server, device, secret := newAccessFixture(t)
	client := &http.Client{Timeout: 10 * time.Second}

	response, data := agentAccess(t, client, server.URL, device, secret, http.MethodGet, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("access = %d %s", response.StatusCode, data)
	}
	body := decodeAccess(t, data)
	if body.Owner != "alice" || body.Device != device {
		t.Fatalf("owner/device: %s", data)
	}
	if len(body.Clients) != 2 {
		t.Fatalf("clients = %d: %s", len(body.Clients), data)
	}
	if shared, ok := sharedByName(body, "bob"); !ok || shared {
		t.Fatalf("bob must be listed without access: %s", data)
	}
	if bytes.Contains(data, []byte(secret)) {
		t.Fatalf("agent secret leaked: %s", data)
	}
}

func TestAgentAccessUpdatesShares(t *testing.T) {
	_, server, device, secret := newAccessFixture(t)
	client := &http.Client{Timeout: 10 * time.Second}

	response, data := agentAccess(t, client, server.URL, device, secret, http.MethodPut, map[string]any{
		"clients": []string{"bob", "bob", "alice", "deleted-user"},
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("put access = %d %s", response.StatusCode, data)
	}
	body := decodeAccess(t, data)
	if shared, _ := sharedByName(body, "bob"); !shared {
		t.Fatalf("bob not shared after update: %s", data)
	}
	if _, ok := sharedByName(body, "deleted-user"); ok {
		t.Fatalf("deleted user must be skipped: %s", data)
	}

	response, data = agentAccess(t, client, server.URL, device, secret, http.MethodPut, map[string]any{
		"clients": []string{},
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("clear access = %d %s", response.StatusCode, data)
	}
	body = decodeAccess(t, data)
	if shared, _ := sharedByName(body, "bob"); shared {
		t.Fatalf("bob still shared: %s", data)
	}
}

func TestAgentAccessRejectsWrongMethodAndLargeLists(t *testing.T) {
	_, server, device, secret := newAccessFixture(t)
	client := &http.Client{Timeout: 10 * time.Second}

	response, _ := agentAccess(t, client, server.URL, device, secret, http.MethodPost, map[string]any{})
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("post = %d", response.StatusCode)
	}

	names := make([]string, 101)
	for i := range names {
		names[i] = "user"
	}
	response, data := agentAccess(t, client, server.URL, device, secret, http.MethodPut, map[string]any{"clients": names})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("large list = %d %s", response.StatusCode, data)
	}
}

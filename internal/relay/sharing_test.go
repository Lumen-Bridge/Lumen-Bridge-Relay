package relay_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/store"
)

func getDevices(t *testing.T, url, token string) []byte {
	t.Helper()
	request, _ := http.NewRequest(http.MethodGet, url+"/api/auth/devices", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("devices = %d %s", response.StatusCode, body)
	}
	return body
}

func loginUser(t *testing.T, url, username, password string) string {
	t.Helper()
	response, body := postJSON(t, &http.Client{Timeout: 10 * time.Second}, url+"/api/auth/login", map[string]string{
		"username": username,
		"password": password,
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login %s = %d %s", username, response.StatusCode, body)
	}
	var login struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &login); err != nil || login.AccessToken == "" {
		t.Fatalf("login body: %v %s", err, body)
	}
	return login.AccessToken
}

func TestPairingAndDeviceSharing(t *testing.T) {
	st, server, alice, _ := newStoredRelay(t)
	bob, _, err := st.CreateUser("bob", "bob-password-123", store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	aliceToken := loginUser(t, server.URL, "alice", "alice-password-123")
	bobToken := loginUser(t, server.URL, "bob", "bob-password-123")

	response, body := postJSON(t, client, server.URL+"/api/auth/pairing", map[string]any{}, aliceToken)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("pairing = %d %s", response.StatusCode, body)
	}
	var pairing struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &pairing); err != nil || pairing.Code == "" {
		t.Fatalf("pairing body: %v %s", err, body)
	}

	response, body = postJSON(t, client, server.URL+"/api/agent/enroll", map[string]any{
		"pairing_code":  pairing.Code,
		"device_name":   "Shared PC",
		"instance_id":   "instance-shared-1",
		"agent_version": "0.4.0",
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("enroll = %d %s", response.StatusCode, body)
	}
	var enrolled struct {
		DeviceID    string `json:"device_id"`
		AgentSecret string `json:"agent_secret"`
	}
	if err := json.Unmarshal(body, &enrolled); err != nil || enrolled.DeviceID == "" || enrolled.AgentSecret == "" {
		t.Fatalf("enroll body: %v %s", err, body)
	}
	if err := st.UpdateDeviceSecrets(enrolled.DeviceID, "lm-key", "plugin-token"); err != nil {
		t.Fatal(err)
	}

	// The code is one-time.
	response, _ = postJSON(t, client, server.URL+"/api/agent/enroll", map[string]any{
		"pairing_code": pairing.Code,
		"instance_id":  "instance-shared-2",
	}, "")
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reused code = %d", response.StatusCode)
	}

	// The same physical server cannot be claimed by another client.
	response, _ = postJSON(t, client, server.URL+"/api/agent/enroll", map[string]any{
		"username":    "bob",
		"password":    "bob-password-123",
		"instance_id": "instance-shared-1",
	}, "")
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("cross-user enroll = %d", response.StatusCode)
	}

	setShares := func(clients []string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"clients": clients})
		request, _ := http.NewRequest(http.MethodPost, server.URL+"/api/agent/shares", bytes.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Device", enrolled.DeviceID)
		request.Header.Set("Authorization", "Bearer "+enrolled.AgentSecret)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("shares = %d", response.StatusCode)
		}
	}

	setShares([]string{bob.Username, "deleted-user"})
	body = getDevices(t, server.URL, bobToken)
	var list struct {
		Devices []struct {
			ID     string `json:"id"`
			Access string `json:"access"`
			Owner  string `json:"owner"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Devices) != 1 || list.Devices[0].ID != enrolled.DeviceID ||
		list.Devices[0].Access != "shared" || list.Devices[0].Owner != "alice" {
		t.Fatalf("shared device missing: %s", body)
	}
	if bytes.Contains(body, []byte("plugin-token")) || bytes.Contains(body, []byte("lm-key")) {
		t.Fatalf("owner secrets leaked to shared client: %s", body)
	}

	setShares(nil)
	body = getDevices(t, server.URL, bobToken)
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Devices) != 0 {
		t.Fatalf("revoked share still visible: %s", body)
	}

	// Alice still owns the server.
	body = getDevices(t, server.URL, aliceToken)
	if !bytes.Contains(body, []byte(`"access":"owner"`)) ||
		!bytes.Contains(body, []byte(`"api_key":"lm-key"`)) ||
		!bytes.Contains(body, []byte(`"plugin_token":"plugin-token"`)) {
		t.Fatalf("owner tokens missing: %s", body)
	}
	_ = alice
}

package relay_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func syncLogin(t *testing.T, serverURL string) string {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	response, body := postJSON(t, client, serverURL+"/api/auth/login", map[string]string{
		"username": "alice",
		"password": "alice-password-123",
	}, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d: %s", response.StatusCode, body)
	}
	var login struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &login); err != nil || login.AccessToken == "" {
		t.Fatalf("login body: %v %s", err, body)
	}
	return login.AccessToken
}

func syncGet(t *testing.T, serverURL, path, token string) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, serverURL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	return response, data
}

func TestSyncDevicesKeysRecordsAndBlobs(t *testing.T) {
	_, server, _, _ := newStoredRelay(t)
	token := syncLogin(t, server.URL)
	client := &http.Client{Timeout: 10 * time.Second}
	publicKey := base64.StdEncoding.EncodeToString(make([]byte, 32))

	response, body := postJSON(t, client, server.URL+"/api/sync/devices", map[string]string{
		"device_id": "device-a", "name": "Ноутбук", "public_key": publicKey,
	}, token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("register a: %d %s", response.StatusCode, body)
	}
	response, body = postJSON(t, client, server.URL+"/api/sync/devices", map[string]string{
		"device_id": "device-b", "name": "Телефон", "public_key": publicKey,
	}, token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("register b: %d %s", response.StatusCode, body)
	}

	response, body = syncGet(t, server.URL, "/api/sync/devices", token)
	if response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"device-a"`)) {
		t.Fatalf("devices: %d %s", response.StatusCode, body)
	}

	wrapped := base64.StdEncoding.EncodeToString(make([]byte, 76))
	response, body = postJSON(t, client, server.URL+"/api/sync/key", map[string]any{
		"target_device_id": "device-b", "sender_device_id": "device-a",
		"epoch": 1, "wrapped_key": wrapped,
	}, token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("key: %d %s", response.StatusCode, body)
	}
	response, body = syncGet(t, server.URL, "/api/sync/key?device=device-b", token)
	if response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(wrapped)) {
		t.Fatalf("key read: %d %s", response.StatusCode, body)
	}

	response, body = postJSON(t, client, server.URL+"/api/sync/changes", map[string]any{
		"records": []map[string]any{{
			"chat_id": "chat-1", "device_id": "device-a", "revision": 100,
			"deleted": false, "ciphertext": base64.StdEncoding.EncodeToString([]byte("secret")),
		}},
	}, token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("push: %d %s", response.StatusCode, body)
	}
	response, body = syncGet(t, server.URL, "/api/sync/changes?since=0", token)
	if response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"chat-1"`)) ||
		!bytes.Contains(body, []byte(base64.StdEncoding.EncodeToString([]byte("secret")))) {
		t.Fatalf("pull: %d %s", response.StatusCode, body)
	}

	blobID := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	request, _ := http.NewRequest(http.MethodPut, server.URL+"/api/sync/blobs/"+blobID, bytes.NewReader([]byte("ciphertext")))
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("blob put: %d %s", response.StatusCode, body)
	}
	response, body = syncGet(t, server.URL, "/api/sync/blobs/"+blobID, token)
	if response.StatusCode != http.StatusOK || string(body) != "ciphertext" {
		t.Fatalf("blob get: %d %q", response.StatusCode, body)
	}

	response, body = syncGet(t, server.URL, "/api/sync/status", token)
	if response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"blobs":1`)) {
		t.Fatalf("status: %d %s", response.StatusCode, body)
	}

	response, body = postJSON(t, client, server.URL+"/api/sync/devices/revoke", map[string]string{
		"device_id": "device-b",
	}, token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", response.StatusCode, body)
	}
	response, body = syncGet(t, server.URL, "/api/sync/key?device="+url.QueryEscape("device-b"), token)
	if response.StatusCode != http.StatusOK || bytes.Contains(body, []byte(wrapped)) {
		t.Fatalf("envelope survived revoke: %d %s", response.StatusCode, body)
	}
}

func TestSyncRequiresAccessToken(t *testing.T) {
	_, server, _, _ := newStoredRelay(t)
	response, err := http.Get(server.URL + "/api/sync/devices")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.StatusCode)
	}
}

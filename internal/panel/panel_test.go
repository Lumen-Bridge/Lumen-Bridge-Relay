package panel_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/panel"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/store"
)

type fixture struct {
	panel    *panel.Server
	store    *store.Store
	admin    *store.User
	device   *store.Device
	session  string
	csrf     string
	basePath string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, nil)
}

func newFixtureWith(t *testing.T, mutate func(*panel.Config)) *fixture {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "relay.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	admin, _, err := st.CreateUser("admin", "password123", store.RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	device, _, err := st.CreateDevice(
		admin.ID, "home-pc", "instance-1", "http://192.168.1.5:1234",
		"http://192.168.1.5:1235", "http://192.168.1.5:1236",
		"test-e2e-key", "0.3.1", "lmstudio,bridge,plugin", 5,
	)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	if _, _, err := st.CreateToken(admin.ID, device.ID, store.TokenAccess, time.Hour, []string{"chat"}); err != nil {
		t.Fatalf("create token: %v", err)
	}
	session, csrf, err := st.CreateSession(admin.ID, time.Hour)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	panelCfg := panel.Config{
		BasePath:          "/secret/panel",
		PublicURL:         "https://relay.example",
		Version:           "0.3.1",
		DBPath:            dbPath,
		MaxDevicesPerUser: 5,
		EnrollmentEnabled: true,
	}
	if mutate != nil {
		mutate(&panelCfg)
	}
	p, err := panel.New(st, panelCfg, func(string) (bool, int) { return true, 0 }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("new panel: %v", err)
	}
	return &fixture{
		panel:    p,
		store:    st,
		admin:    admin,
		device:   device,
		session:  session,
		csrf:     csrf,
		basePath: "/secret/panel",
	}
}

func (f *fixture) get(t *testing.T, path string, withAuth bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if withAuth {
		req.AddCookie(&http.Cookie{Name: "lm_relay_panel", Value: f.session})
	}
	rec := httptest.NewRecorder()
	f.panel.Handler().ServeHTTP(rec, req)
	return rec
}

func (f *fixture) post(t *testing.T, path string, values url.Values, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	if values == nil {
		values = url.Values{}
	}
	if withCSRF {
		values.Set("csrf", f.csrf)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "lm_relay_panel", Value: f.session})
	rec := httptest.NewRecorder()
	f.panel.Handler().ServeHTTP(rec, req)
	return rec
}

func TestPanelRequiresLogin(t *testing.T) {
	f := newFixture(t)
	rec := f.get(t, f.basePath+"/", false)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if location := rec.Header().Get("Location"); !strings.HasSuffix(location, "/login") {
		t.Fatalf("location = %q", location)
	}
}

func TestPanelPagesRender(t *testing.T) {
	f := newFixture(t)
	pages := []string{
		f.basePath + "/",
		f.basePath + "/devices",
		f.basePath + "/devices/" + f.device.ID,
		f.basePath + "/users",
		f.basePath + "/users/" + f.admin.ID,
		f.basePath + "/tokens",
		f.basePath + "/audit",
		f.basePath + "/settings",
	}
	for _, page := range pages {
		rec := f.get(t, page, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", page, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "</html>") || !strings.Contains(body, "lm-relay 0.3.1") {
			t.Fatalf("%s: page did not render fully (%d bytes)", page, len(body))
		}
		if !strings.Contains(body, `class="sidebar"`) || !strings.Contains(body, "/assets/app.js") {
			t.Fatalf("%s: panel shell or script missing", page)
		}
	}
}

func TestPanelStatusJSON(t *testing.T) {
	f := newFixture(t)
	rec := f.get(t, f.basePath+"/status.json", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"devices"`) || !strings.Contains(body, `"online"`) {
		t.Fatalf("unexpected status body: %s", body)
	}
}

func TestPanelTriggersUpdate(t *testing.T) {
	dir := t.TempDir()
	request := filepath.Join(dir, "update.request")
	status := filepath.Join(dir, "update.status")
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/releases/latest") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
	}))
	t.Cleanup(github.Close)
	f := newFixtureWith(t, func(cfg *panel.Config) {
		cfg.UpdateEnabled = true
		cfg.UpdateRequestFile = request
		cfg.UpdateStatusFile = status
		cfg.UpdateRepo = "test/repo"
		cfg.UpdateAPI = github.URL
	})
	if err := os.WriteFile(status, []byte("2026-12-08T10:00:00Z updated to 0.6.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	page := f.get(t, f.basePath+"/settings", true)
	if page.Code != http.StatusOK {
		t.Fatalf("settings = %d", page.Code)
	}
	body := page.Body.String()
	if !strings.Contains(body, "Обновить до 9.9.9") || !strings.Contains(body, "updated to 0.6.0") {
		t.Fatalf("update card missing: %s", body)
	}

	if rec := f.post(t, f.basePath+"/update", nil, false); rec.Code != http.StatusForbidden {
		t.Fatalf("update without CSRF = %d", rec.Code)
	}
	if _, err := os.Stat(request); err == nil {
		t.Fatal("request file was written without a CSRF token")
	}

	rec := f.post(t, f.basePath+"/update", nil, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("update = %d", rec.Code)
	}
	data, err := os.ReadFile(request)
	if err != nil {
		t.Fatalf("request file: %v", err)
	}
	if !strings.Contains(string(data), "admin") {
		t.Fatalf("request payload: %s", data)
	}
}

func TestPanelDoesNotOfferCurrentVersion(t *testing.T) {
	dir := t.TempDir()
	request := filepath.Join(dir, "update.request")
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v0.3.1"}`))
	}))
	t.Cleanup(github.Close)
	f := newFixtureWith(t, func(cfg *panel.Config) {
		cfg.UpdateEnabled = true
		cfg.UpdateRequestFile = request
		cfg.UpdateRepo = "test/repo"
		cfg.UpdateAPI = github.URL
	})

	page := f.get(t, f.basePath+"/settings", true)
	body := page.Body.String()
	if strings.Contains(body, "Обновить до") {
		t.Fatalf("button offered for the current version: %s", body)
	}
	if !strings.Contains(body, "Установлена последняя версия") {
		t.Fatalf("up-to-date badge missing: %s", body)
	}

	rec := f.post(t, f.basePath+"/update", nil, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("update = %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); !strings.Contains(location, "notice=") {
		t.Fatalf("missing notice redirect: %q", location)
	}
	if _, err := os.Stat(request); err == nil {
		t.Fatal("request file was written for the current version")
	}
}

func TestPanelUpdateHiddenWhenDisabled(t *testing.T) {
	f := newFixture(t)
	page := f.get(t, f.basePath+"/settings", true)
	if strings.Contains(page.Body.String(), "Обновить relay") {
		t.Fatal("update button is visible without configuration")
	}
	rec := f.post(t, f.basePath+"/update", nil, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("disabled update = %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.Contains(location, "error=") {
		t.Fatalf("missing error redirect: %q", location)
	}
}

func TestPanelRejectsMissingCSRF(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, f.basePath+"/devices/revoke", url.Values{"id": {f.device.ID}}, false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	device, err := f.store.DeviceByID(f.device.ID)
	if err != nil {
		t.Fatalf("device: %v", err)
	}
	if device.Revoked() {
		t.Fatal("device was revoked without a CSRF token")
	}
}

func TestPanelRevokesToken(t *testing.T) {
	f := newFixture(t)
	device, _, err := f.store.CreateDevice(
		f.admin.ID, "second", "instance-2", "", "", "", "", "0.3.1", "", 5,
	)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	value, token, err := f.store.CreateToken(f.admin.ID, device.ID, store.TokenAccess, time.Hour, nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	rec := f.post(t, f.basePath+"/tokens/revoke", url.Values{"id": {token.ID}}, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if _, _, _, err := f.store.VerifyToken(value); err == nil {
		t.Fatal("revoked token still verifies")
	}
}

func TestPanelKeepsLastAdmin(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, f.basePath+"/users/role", url.Values{
		"id":   {f.admin.ID},
		"role": {store.RoleUser},
	}, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	user, err := f.store.UserByID(f.admin.ID)
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	if !user.IsAdmin() {
		t.Fatal("last admin was demoted")
	}
}

func TestPanelDeletesOnlyRevokedDevices(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, f.basePath+"/devices/delete", url.Values{"id": {f.device.ID}}, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if _, err := f.store.DeviceByID(f.device.ID); err != nil {
		t.Fatalf("active device was deleted: %v", err)
	}

	rec = f.post(t, f.basePath+"/devices/revoke", url.Values{"id": {f.device.ID}}, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("revoke status = %d", rec.Code)
	}
	rec = f.post(t, f.basePath+"/devices/delete", url.Values{"id": {f.device.ID}}, true)
	if rec.Code != http.StatusFound {
		t.Fatalf("delete status = %d", rec.Code)
	}
	if _, err := f.store.DeviceByID(f.device.ID); err == nil {
		t.Fatal("revoked device was not deleted")
	}
}

func TestPanelAuditFilter(t *testing.T) {
	f := newFixture(t)
	f.store.Audit(f.admin.ID, "device.rename", "rename-target", "127.0.0.1")
	f.store.Audit(f.admin.ID, "token.revoke", "token-target", "127.0.0.1")

	rec := f.get(t, f.basePath+"/audit?action=token.revoke", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "token-target") || strings.Contains(body, "rename-target") {
		t.Fatalf("audit filter did not apply")
	}
}

func TestPanelLogoutRequiresCSRF(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, f.basePath+"/logout", nil, false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if _, _, err := f.store.VerifySession(f.session); err != nil {
		t.Fatalf("session was deleted without CSRF: %v", err)
	}
}

package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestUsersAndPasswords(t *testing.T) {
	st := newTestStore(t)
	user, password, err := st.CreateUser("alice", "", RoleUser)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(password) < 8 {
		t.Fatalf("generated password too short: %q", password)
	}
	if _, err := st.Authenticate("alice", "wrong-password"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong password: %v", err)
	}
	got, err := st.Authenticate("ALICE", password)
	if err != nil || got.ID != user.ID {
		t.Fatalf("authenticate: %v %+v", err, got)
	}
	if err := st.SetUserDisabled(user.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate("alice", password); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled user: %v", err)
	}
	if err := st.SetUserDisabled(user.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserPassword(user.ID, "new-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate("alice", "new-password-123"); err != nil {
		t.Fatalf("new password: %v", err)
	}
}

func TestDeviceEnrollmentAndLimit(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	device, secret, err := st.CreateDevice(user.ID, "Home PC", "instance-1", "http://192.168.1.5:1234", "", "", "key", "0.3.0", "lmstudio,bridge,plugin", 1)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	if device.ID == "" || secret == "" {
		t.Fatal("empty device result")
	}
	if _, err := st.VerifyAgent(device.ID, "wrong"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong agent secret: %v", err)
	}
	got, err := st.VerifyAgent(device.ID, secret)
	if err != nil || got.ID != device.ID {
		t.Fatalf("verify agent: %v", err)
	}
	if _, _, err := st.CreateDevice(user.ID, "Second", "instance-2", "", "", "", "", "", "", 1); !errors.Is(err, ErrDeviceLimit) {
		t.Fatalf("device limit: %v", err)
	}
	// Re-enrolling the same instance rotates the secret instead of adding one.
	again, newSecret, err := st.CreateDevice(user.ID, "Home PC 2", "instance-1", "http://192.168.1.6:1234", "", "", "key2", "0.3.1", "lmstudio", 1)
	if err != nil || again.ID != device.ID || newSecret == secret {
		t.Fatalf("re-enroll: %v %+v", err, again)
	}
	if _, err := st.VerifyAgent(device.ID, secret); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old secret still works: %v", err)
	}
	if _, err := st.VerifyAgent(device.ID, newSecret); err != nil {
		t.Fatalf("new secret: %v", err)
	}
	if err := st.UpdateDeviceMeta(device.ID, "http://192.168.1.6:1234", "", "", "key2", "0.3.1", ""); err != nil {
		t.Fatal(err)
	}
	devices, err := st.ListDevices(user.ID)
	if err != nil || len(devices) != 1 || devices[0].LocalLMStudio == "" {
		t.Fatalf("list devices: %v %+v", err, devices)
	}
	if err := st.RevokeDevice(device.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.VerifyAgent(device.ID, newSecret); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked device accepted: %v", err)
	}
}

func TestAccessAndRefreshTokens(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := st.CreateDevice(user.ID, "PC", "i-1", "", "", "", "", "", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	access, _, err := st.CreateToken(user.ID, "", TokenAccess, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, gotUser, _, err := st.VerifyToken(access)
	if err != nil || token.UserID != user.ID || gotUser.ID != user.ID {
		t.Fatalf("verify access: %v", err)
	}
	if _, _, _, err := st.VerifyToken("not-a-token"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad token: %v", err)
	}

	refresh, _, err := st.CreateToken(user.ID, "", TokenRefresh, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	newAccess, newRefresh, _, err := st.RotateRefresh(refresh, time.Minute, time.Hour)
	if err != nil || newAccess == "" || newRefresh == "" {
		t.Fatalf("rotate: %v", err)
	}
	if _, _, _, err := st.VerifyToken(refresh); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old refresh still works: %v", err)
	}

	legacy, _, err := st.CreateToken(user.ID, device.ID, TokenLegacy, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, linked, err := st.VerifyToken(legacy)
	if err != nil || linked == nil || linked.ID != device.ID {
		t.Fatalf("legacy device token: %v %+v", err, linked)
	}
	if err := st.RevokeToken(legacy); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.VerifyToken(legacy); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked token: %v", err)
	}
}

func TestSessionsAndSettings(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("admin", "password-123", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	value, csrf, err := st.CreateSession(user.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	session, got, err := st.VerifySession(value)
	if err != nil || session.CSRF != csrf || got.ID != user.ID {
		t.Fatalf("session: %v", err)
	}
	if err := st.DeleteSession(value); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.VerifySession(value); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("deleted session: %v", err)
	}
	if _, ok, err := st.Setting("missing"); err != nil || ok {
		t.Fatalf("missing setting: %v %v", err, ok)
	}
	if err := st.SetSetting("panel_path", "/x/panel"); err != nil {
		t.Fatal(err)
	}
	if value, ok, _ := st.Setting("panel_path"); !ok || value != "/x/panel" {
		t.Fatalf("setting roundtrip: %q %v", value, ok)
	}
}

func TestImportLegacyDevices(t *testing.T) {
	st := newTestStore(t)
	admin, _, err := st.CreateUser("admin", "password-123", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	err = st.ImportLegacy(admin.ID, map[string]LegacyDevice{
		"home-pc": {
			ID:          "home-pc",
			AgentSecret: "agent-secret-0123456789",
			AccessToken: "access-token-0123456789",
			Services:    []string{"lmstudio", "bridge"},
		},
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	device, err := st.DeviceByID("home-pc")
	if err != nil || device.UserID != admin.ID || len(device.Services) != 2 {
		t.Fatalf("imported device: %v %+v", err, device)
	}
	if _, err := st.VerifyAgent("home-pc", "agent-secret-0123456789"); err != nil {
		t.Fatalf("imported agent secret: %v", err)
	}
	if _, _, linked, err := st.VerifyToken("access-token-0123456789"); err != nil || linked.ID != "home-pc" {
		t.Fatalf("imported access token: %v", err)
	}
}

func TestTokenListingFiltersAndRevocation(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := st.CreateDevice(user.ID, "Home PC", "instance-1", "", "", "", "", "0.3.1", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	_, access, err := st.CreateToken(user.ID, device.ID, TokenAccess, time.Hour, []string{"chat"})
	if err != nil {
		t.Fatal(err)
	}
	refreshValue, refresh, err := st.CreateToken(user.ID, device.ID, TokenRefresh, 24*time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, expired, err := st.CreateToken(user.ID, device.ID, TokenAccess, time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	revokedValue, revoked, err := st.CreateToken(user.ID, device.ID, TokenAccess, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeToken(revokedValue); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)

	all, total, err := st.ListTokens(TokenFilter{})
	if err != nil || total != 4 || len(all) != 4 {
		t.Fatalf("all tokens: total=%d len=%d err=%v", total, len(all), err)
	}
	if all[0].Username != "alice" || all[0].DeviceName != "Home PC" {
		t.Fatalf("missing display names: %+v", all[0])
	}

	active, total, err := st.ListTokens(TokenFilter{State: "active"})
	if err != nil || total != 2 {
		t.Fatalf("active tokens: total=%d err=%v", total, err)
	}
	_ = active
	if _, total, _ := st.ListTokens(TokenFilter{State: "expired"}); total != 1 {
		t.Fatalf("expired tokens: total=%d", total)
	}
	if _, total, _ := st.ListTokens(TokenFilter{State: "revoked"}); total != 1 {
		t.Fatalf("revoked tokens: total=%d", total)
	}
	if _, total, _ := st.ListTokens(TokenFilter{Kind: TokenRefresh}); total != 1 {
		t.Fatalf("refresh tokens: total=%d", total)
	}
	if _, total, _ := st.ListTokens(TokenFilter{Query: "home"}); total != 4 {
		t.Fatalf("query tokens: total=%d", total)
	}
	if _, total, _ := st.ListTokens(TokenFilter{DeviceID: device.ID}); total != 4 {
		t.Fatalf("device tokens: total=%d", total)
	}

	if err := st.RevokeTokenByID(refresh.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.VerifyToken(refreshValue); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("refresh token still works: %v", err)
	}
	if err := st.RevokeTokenByID(access.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeTokenByID(access.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double revoke: %v", err)
	}
	_ = expired
	_ = revoked
}

func TestTokenCountsAndPruning(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}

	accessValue, _, err := st.CreateToken(user.ID, "", TokenAccess, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	refreshValue, _, err := st.CreateToken(user.ID, "", TokenRefresh, 48*time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, oldAccess, err := st.CreateToken(user.ID, "", TokenAccess, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, oldRefresh, err := st.CreateToken(user.ID, "", TokenRefresh, 48*time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, recentExpired, err := st.CreateToken(user.ID, "", TokenAccess, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}

	day := int64(24 * time.Hour / time.Millisecond)
	now := nowMs()
	if _, err := st.db.Exec(`UPDATE tokens SET expires_at = ? WHERE id = ?`, now-8*day, oldAccess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE tokens SET revoked_at = ? WHERE id = ?`, now-31*day, oldRefresh.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE tokens SET expires_at = ? WHERE id = ?`, now-day, recentExpired.ID); err != nil {
		t.Fatal(err)
	}

	counts, err := st.TokenCounts()
	if err != nil {
		t.Fatal(err)
	}
	want := TokenCounts{Active: 2, ActiveAccess: 1, ActiveRefresh: 1, Expired: 2, Revoked: 1}
	if counts != want {
		t.Fatalf("counts = %+v, want %+v", counts, want)
	}

	removed, err := st.PruneTokens(7*24*time.Hour, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("pruned = %d, want 2", removed)
	}
	counts, err = st.TokenCounts()
	if err != nil {
		t.Fatal(err)
	}
	want = TokenCounts{Active: 2, ActiveAccess: 1, ActiveRefresh: 1, Expired: 1}
	if counts != want {
		t.Fatalf("counts after prune = %+v, want %+v", counts, want)
	}
	if _, total, err := st.ListTokens(TokenFilter{}); err != nil || total != 3 {
		t.Fatalf("tokens after prune: total=%d err=%v", total, err)
	}
	if _, _, _, err := st.VerifyToken(accessValue); err != nil {
		t.Fatalf("active access token was pruned: %v", err)
	}
	if _, _, _, err := st.VerifyToken(refreshValue); err != nil {
		t.Fatalf("active refresh token was pruned: %v", err)
	}
}

func TestDeleteRevokedDevice(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := st.CreateDevice(user.ID, "Home PC", "instance-1", "", "", "", "", "0.3.1", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	value, _, err := st.CreateToken(user.ID, device.ID, TokenAccess, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRevokedDevice(device.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("active device delete: %v", err)
	}
	if err := st.RevokeDevice(device.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRevokedDevice(device.ID); err != nil {
		t.Fatalf("delete revoked: %v", err)
	}
	if _, err := st.DeviceByID(device.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("device still exists: %v", err)
	}
	if _, _, _, err := st.VerifyToken(value); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("token survived device delete: %v", err)
	}
}

func TestAuditFiltersAndActions(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	st.Audit(user.ID, "device.rename", "rename-target", "10.0.0.1")
	st.Audit(user.ID, "token.revoke", "token-target", "10.0.0.2")
	st.Audit("", "panel.login.failed", "unknown", "10.0.0.3")

	entries, total, err := st.ListAuditFiltered(AuditFilter{Action: "token.revoke"})
	if err != nil || total != 1 || entries[0].Target != "token-target" {
		t.Fatalf("action filter: total=%d err=%v", total, err)
	}
	entries, total, err = st.ListAuditFiltered(AuditFilter{Query: "alice"})
	if err != nil || total != 2 {
		t.Fatalf("query filter: total=%d err=%v", total, err)
	}
	_ = entries
	entries, total, err = st.ListAuditFiltered(AuditFilter{Limit: -1})
	if err != nil || total != 3 || len(entries) != 3 {
		t.Fatalf("unlimited filter: total=%d len=%d err=%v", total, len(entries), err)
	}
	actions, err := st.AuditActions()
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(actions, ",")
	for _, want := range []string{"device.rename", "panel.login.failed", "token.revoke"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing action %q in %v", want, actions)
		}
	}
}

func TestPairingCodes(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	code, expires, err := st.CreatePairingCode(user.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 11 || expires <= nowMs() {
		t.Fatalf("bad code %q %d", code, expires)
	}
	got, err := st.ConsumePairingCode(strings.ToLower(code))
	if err != nil || got.ID != user.ID {
		t.Fatalf("consume: %v %+v", err, got)
	}
	if _, err := st.ConsumePairingCode(code); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("code reused: %v", err)
	}
	next, _, err := st.CreatePairingCode(user.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ConsumePairingCode("AAAAA-AAAAA"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("invalid code: %v", err)
	}
	if _, err := st.ConsumePairingCode(next); err != nil {
		t.Fatalf("second code: %v", err)
	}
}

func TestDeviceBindingAndSharing(t *testing.T) {
	st := newTestStore(t)
	alice, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	bob, _, err := st.CreateUser("bob", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := st.CreateDevice(alice.ID, "Home PC", "instance-share", "", "", "", "", "0.4.0", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateDevice(bob.ID, "Other", "instance-share", "", "", "", "", "0.4.0", "", 5); !errors.Is(err, ErrBound) {
		t.Fatalf("global instance conflict: %v", err)
	}
	owned, err := st.ListAccessibleDevices(alice.ID)
	if err != nil || len(owned) != 1 {
		t.Fatalf("owner list: %v %v", owned, err)
	}
	if shared, _ := st.ListAccessibleDevices(bob.ID); len(shared) != 0 {
		t.Fatalf("unexpected share: %v", shared)
	}
	if err := st.SetDeviceShares(device.ID, []string{bob.ID}, "agent"); err != nil {
		t.Fatal(err)
	}
	if shared, _ := st.ListAccessibleDevices(bob.ID); len(shared) != 1 || shared[0].ID != device.ID {
		t.Fatalf("shared list: %v", shared)
	}
	ok, err := st.DeviceAccess(device, bob.ID)
	if err != nil || !ok {
		t.Fatalf("access: %v %v", ok, err)
	}
	shares, err := st.ListDeviceShares(device.ID)
	if err != nil || len(shares) != 1 || !shares[0].Active() {
		t.Fatalf("shares: %v %v", shares, err)
	}
	if err := st.SetDeviceShares(device.ID, nil, "agent"); err != nil {
		t.Fatal(err)
	}
	if shared, _ := st.ListAccessibleDevices(bob.ID); len(shared) != 0 {
		t.Fatalf("share not revoked: %v", shared)
	}
	shares, _ = st.ListDeviceShares(device.ID)
	if len(shares) != 1 || shares[0].Active() {
		t.Fatalf("revoked history missing: %v", shares)
	}
}

func TestOwnerChangeClearsShares(t *testing.T) {
	st := newTestStore(t)
	alice, _, _ := st.CreateUser("alice", "password-123", RoleUser)
	bob, _, _ := st.CreateUser("bob", "password-123", RoleUser)
	carol, _, _ := st.CreateUser("carol", "password-123", RoleUser)
	device, _, err := st.CreateDevice(alice.ID, "Home PC", "instance-owner", "", "", "", "", "0.4.0", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetDeviceShares(device.ID, []string{carol.ID}, "agent"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetDeviceOwner(device.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if shared, _ := st.ListAccessibleDevices(carol.ID); len(shared) != 0 {
		t.Fatalf("shares survived owner change: %v", shared)
	}
}

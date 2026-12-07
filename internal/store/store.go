// Package store persists relay users, devices, tokens and panel sessions in
// SQLite. It has no dependency on the relay HTTP code so it can be tested on
// its own.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/argon2"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound     = errors.New("store: not found")
	ErrConflict     = errors.New("store: already exists")
	ErrUnauthorized = errors.New("store: unauthorized")
	ErrDisabled     = errors.New("store: user disabled")
	ErrDeviceLimit  = errors.New("store: device limit reached")
	ErrBound        = errors.New("store: device is bound to another user")
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	TokenAccess  = "access"
	TokenRefresh = "refresh"
	TokenLegacy  = "legacy"

	argonMemory  = 64 * 1024
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
)

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

// User is an account that can use the app and, for admins, the web panel.
type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string
	Disabled     bool
	CreatedAt    int64
	LastLoginAt  int64
}

func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// Device is one LM Studio machine enrolled by a user.
type Device struct {
	ID              string
	UserID          string
	Username        string
	Name            string
	AgentSecretHash string
	InstanceID      string
	LocalLMStudio   string
	LocalBridge     string
	LocalPlugin     string
	E2EPublicKey    string
	AgentVersion    string
	Services        []string
	APIKey          string
	PluginToken     string
	CreatedAt       int64
	LastSeenAt      int64
	RevokedAt       int64
}

func (d Device) Revoked() bool { return d.RevokedAt > 0 }

// DeviceShare grants one additional client access to a device.
type DeviceShare struct {
	DeviceID  string
	UserID    string
	Username  string
	CreatedAt int64
	CreatedBy string
	RevokedAt int64
}

func (s DeviceShare) Active() bool { return s.RevokedAt == 0 }

// Token is an app access token, a refresh token or a migrated legacy token.
type Token struct {
	ID         string
	UserID     string
	DeviceID   string
	Kind       string
	TokenHash  string
	Scopes     []string
	CreatedAt  int64
	ExpiresAt  int64
	LastUsedAt int64
	RevokedAt  int64
}

// TokenRow is a token with display names for the admin panel. It never
// contains the token hash or plaintext.
type TokenRow struct {
	ID         string
	UserID     string
	Username   string
	DeviceID   string
	DeviceName string
	Kind       string
	Scopes     []string
	CreatedAt  int64
	ExpiresAt  int64
	LastUsedAt int64
	RevokedAt  int64
}

// TokenFilter selects tokens for the admin panel.
type TokenFilter struct {
	UserID   string
	DeviceID string
	Kind     string
	State    string // active, expired or revoked
	Query    string
	Limit    int
	Offset   int
}

// AuditFilter selects journal entries.
type AuditFilter struct {
	UserID string
	Action string
	Query  string
	From   int64
	To     int64
	Limit  int
	Offset int
}

// Session is a browser session for the admin panel.
type Session struct {
	ID         string
	UserID     string
	TokenHash  string
	CSRF       string
	CreatedAt  int64
	ExpiresAt  int64
	LastUsedAt int64
}

// AuditEntry is one line in the admin journal.
type AuditEntry struct {
	ID       int64
	TS       int64
	UserID   string
	Username string
	Action   string
	Target   string
	IP       string
}

// LegacyDevice is a device imported from the old relay.json format.
type LegacyDevice struct {
	ID          string
	AgentSecret string
	AccessToken string
	Services    []string
}

// Open opens or creates the SQLite database.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("store: empty database path")
	}
	dsn := path
	if path != ":memory:" {
		if err := ensureDir(path); err != nil {
			return nil, err
		}
		dsn = "file:" + filepath.ToSlash(path)
	} else {
		dsn = "file::memory:?cache=shared"
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(0)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func ensureDir(path string) error {
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return nil
	}
	return os.MkdirAll(dir, 0o750)
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE COLLATE NOCASE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'user',
			disabled INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			last_login_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS devices (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			agent_secret_hash TEXT NOT NULL,
			instance_id TEXT NOT NULL DEFAULT '',
			local_lmstudio TEXT NOT NULL DEFAULT '',
			local_bridge TEXT NOT NULL DEFAULT '',
			local_plugin TEXT NOT NULL DEFAULT '',
			e2e_public_key TEXT NOT NULL DEFAULT '',
			agent_version TEXT NOT NULL DEFAULT '',
			services TEXT NOT NULL DEFAULT '',
			api_key TEXT NOT NULL DEFAULT '',
			plugin_token TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			revoked_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS devices_instance
			ON devices(user_id, instance_id) WHERE instance_id <> ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS devices_instance_global
			ON devices(instance_id) WHERE instance_id <> ''`,
		`CREATE TABLE IF NOT EXISTS device_shares (
			device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			created_at INTEGER NOT NULL,
			created_by TEXT NOT NULL DEFAULT '',
			revoked_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (device_id, user_id)
		)`,
		`CREATE INDEX IF NOT EXISTS device_shares_user
			ON device_shares(user_id, revoked_at)`,
		`CREATE TABLE IF NOT EXISTS pairing_codes (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			code_hash TEXT NOT NULL UNIQUE,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			used_at INTEGER NOT NULL DEFAULT 0,
			device_id TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS pairing_codes_user
			ON pairing_codes(user_id, used_at)`,
		`CREATE TABLE IF NOT EXISTS tokens (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			device_id TEXT REFERENCES devices(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			scopes TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL DEFAULT 0,
			last_used_at INTEGER NOT NULL DEFAULT 0,
			revoked_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS tokens_hash ON tokens(token_hash)`,
		`CREATE INDEX IF NOT EXISTS tokens_user ON tokens(user_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS tokens_device ON tokens(device_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			csrf TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			last_used_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS audit (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			user_id TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			target TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS audit_ts ON audit(ts)`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS sync_devices (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			public_key TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			revoked_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS sync_devices_user
			ON sync_devices(user_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS sync_envelopes (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			target_device_id TEXT NOT NULL,
			sender_device_id TEXT NOT NULL,
			epoch INTEGER NOT NULL DEFAULT 1,
			wrapped_key TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			UNIQUE(user_id, target_device_id, epoch)
		)`,
		`CREATE INDEX IF NOT EXISTS sync_envelopes_target
			ON sync_envelopes(user_id, target_device_id, epoch)`,
		`CREATE TABLE IF NOT EXISTS sync_records (
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			chat_id TEXT NOT NULL,
			device_id TEXT NOT NULL,
			revision INTEGER NOT NULL,
			deleted INTEGER NOT NULL DEFAULT 0,
			ciphertext BLOB NOT NULL,
			updated_at INTEGER NOT NULL,
			seq INTEGER NOT NULL,
			PRIMARY KEY (user_id, chat_id, device_id)
		)`,
		`CREATE INDEX IF NOT EXISTS sync_records_seq
			ON sync_records(user_id, seq)`,
		`CREATE TABLE IF NOT EXISTS sync_blobs (
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			id TEXT NOT NULL,
			size INTEGER NOT NULL,
			ciphertext BLOB NOT NULL,
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL,
			PRIMARY KEY (user_id, id)
		)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("store: migrate: %w", err)
		}
	}
	for _, column := range []struct{ name, ddl string }{
		{"api_key", `ALTER TABLE devices ADD COLUMN api_key TEXT NOT NULL DEFAULT ''`},
		{"plugin_token", `ALTER TABLE devices ADD COLUMN plugin_token TEXT NOT NULL DEFAULT ''`},
	} {
		if err := s.ensureColumn("devices", column.name, column.ddl); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureColumn(table, column, ddl string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid int
		var name, kind string
		var notNull, primary int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primary); err != nil {
			rows.Close()
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	if _, err := s.db.Exec(ddl); err != nil {
		return fmt.Errorf("store: migrate %s.%s: %w", table, column, err)
	}
	return nil
}

func nowMs() int64 { return time.Now().UnixMilli() }

// ---------------------------------------------------------------- users

// HasUsers reports whether any account exists. It is used for first-run
// bootstrap.
func (s *Store) HasUsers() (bool, error) {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM users`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// CreateUser creates an account. An empty password is replaced by a generated
// one, which is returned so the panel can show it once.
func (s *Store) CreateUser(username, password, role string) (*User, string, error) {
	username = strings.TrimSpace(username)
	if len(username) < 3 {
		return nil, "", errors.New("store: username must have at least 3 characters")
	}
	if role == "" {
		role = RoleUser
	}
	if role != RoleAdmin && role != RoleUser {
		return nil, "", errors.New("store: invalid role")
	}
	if password == "" {
		var err error
		password, err = randomToken(18)
		if err != nil {
			return nil, "", err
		}
	}
	if len(password) < 8 {
		return nil, "", errors.New("store: password must have at least 8 characters")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, "", err
	}
	now := nowMs()
	user := &User{
		ID:           newID("u"),
		Username:     username,
		PasswordHash: hash,
		Role:         role,
		CreatedAt:    now,
	}
	_, err = s.db.Exec(
		`INSERT INTO users(id, username, password_hash, role, created_at)
		 VALUES(?, ?, ?, ?, ?)`,
		user.ID, user.Username, user.PasswordHash, user.Role, user.CreatedAt,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, "", ErrConflict
		}
		return nil, "", err
	}
	return user, password, nil
}

// Authenticate checks a username and password.
func (s *Store) Authenticate(username, password string) (*User, error) {
	user, err := s.UserByUsername(username)
	if err != nil {
		// Burn a similar amount of CPU for unknown users.
		_ = verifyPassword(dummyHash, password)
		return nil, ErrUnauthorized
	}
	if user.Disabled {
		return nil, ErrDisabled
	}
	if !verifyPassword(user.PasswordHash, password) {
		return nil, ErrUnauthorized
	}
	now := nowMs()
	_, _ = s.db.Exec(`UPDATE users SET last_login_at = ? WHERE id = ?`, now, user.ID)
	user.LastLoginAt = now
	return user, nil
}

const dummyHash = "$argon2id$v=19$m=65536,t=3,p=2$MDAwMDAwMDAwMDAwMDAwMA$MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA"

// UserByID returns one account.
func (s *Store) UserByID(id string) (*User, error) {
	row := s.db.QueryRow(`SELECT id, username, password_hash, role, disabled, created_at, last_login_at FROM users WHERE id = ?`, id)
	return scanUser(row)
}

// UserByUsername returns one account by its case-insensitive name.
func (s *Store) UserByUsername(username string) (*User, error) {
	row := s.db.QueryRow(`SELECT id, username, password_hash, role, disabled, created_at, last_login_at FROM users WHERE username = ?`, strings.TrimSpace(username))
	return scanUser(row)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (*User, error) {
	var user User
	var disabled int
	err := row.Scan(&user.ID, &user.Username, &user.PasswordHash, &user.Role, &disabled, &user.CreatedAt, &user.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	user.Disabled = disabled != 0
	return &user, nil
}

// ListUsers returns all accounts.
func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, username, password_hash, role, disabled, created_at, last_login_at FROM users ORDER BY username COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []User
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, *user)
	}
	return users, rows.Err()
}

// SetUserRole promotes or demotes an account.
func (s *Store) SetUserRole(id, role string) error {
	if role != RoleAdmin && role != RoleUser {
		return errors.New("store: invalid role")
	}
	result, err := s.db.Exec(`UPDATE users SET role = ? WHERE id = ?`, role, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetUserDisabled enables or disables an account.
func (s *Store) SetUserDisabled(id string, disabled bool) error {
	value := 0
	if disabled {
		value = 1
	}
	result, err := s.db.Exec(`UPDATE users SET disabled = ? WHERE id = ?`, value, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUser removes an account. Foreign keys cascade to its devices,
// shares, pairing codes, tokens, sessions and sync records. Audit rows are
// intentionally kept as history.
func (s *Store) DeleteUser(id string) error {
	result, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetUserPassword changes a password.
func (s *Store) SetUserPassword(id, password string) error {
	if len(password) < 8 {
		return errors.New("store: password must have at least 8 characters")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	result, err := s.db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------- devices

// ReenrollDevice updates an existing device owned by userID and rotates its
// agent secret. It is used when an agent already has a device_id from the old
// relay.json configuration.
func (s *Store) ReenrollDevice(userID, deviceID, name, instanceID, localLM, localBridge, localPlugin, e2eKey, agentVersion, servicesCSV string) (*Device, string, error) {
	existing, err := s.DeviceByID(deviceID)
	if err != nil {
		return nil, "", err
	}
	if existing.UserID != userID {
		return nil, "", ErrBound
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID != "" {
		if other, err := s.DeviceByInstance(instanceID); err == nil && other.ID != deviceID {
			return nil, "", ErrBound
		} else if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, "", err
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = existing.Name
	}
	secret, err := randomToken(32)
	if err != nil {
		return nil, "", err
	}
	hash := hashToken(secret)
	_, err = s.db.Exec(
		`UPDATE devices SET name = ?, agent_secret_hash = ?, instance_id = ?,
		 local_lmstudio = ?, local_bridge = ?, local_plugin = ?,
		 e2e_public_key = ?, agent_version = ?, services = ?, revoked_at = 0
		 WHERE id = ?`,
		name, hash, strings.TrimSpace(instanceID), localLM, localBridge,
		localPlugin, e2eKey, agentVersion, servicesCSV, deviceID,
	)
	if err != nil {
		return nil, "", err
	}
	existing.Name = name
	existing.AgentSecretHash = hash
	existing.InstanceID = strings.TrimSpace(instanceID)
	existing.LocalLMStudio = localLM
	existing.LocalBridge = localBridge
	existing.LocalPlugin = localPlugin
	existing.E2EPublicKey = e2eKey
	existing.AgentVersion = agentVersion
	existing.Services = splitServices(servicesCSV)
	existing.RevokedAt = 0
	return existing, secret, nil
}

// CreateDevice enrolls a device, or updates the one with the same instance id.
// The agent secret is returned in plaintext exactly once.
func (s *Store) CreateDevice(userID, name, instanceID, localLM, localBridge, localPlugin, e2eKey, agentVersion, servicesCSV string, maxDevices int) (*Device, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "LM Studio"
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID != "" {
		other, err := s.DeviceByInstance(instanceID)
		if err == nil && other.UserID != userID {
			return nil, "", ErrBound
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, "", err
		}
	}
	secret, err := randomToken(32)
	if err != nil {
		return nil, "", err
	}
	hash := hashToken(secret)
	now := nowMs()

	if instanceID != "" {
		existing, err := s.deviceByInstance(userID, instanceID)
		if err == nil {
			_, err = s.db.Exec(
				`UPDATE devices SET name = ?, agent_secret_hash = ?, local_lmstudio = ?,
				 local_bridge = ?, local_plugin = ?, e2e_public_key = ?,
				 agent_version = ?, services = ?, revoked_at = 0 WHERE id = ?`,
				name, hash, localLM, localBridge, localPlugin, e2eKey,
				agentVersion, servicesCSV, existing.ID,
			)
			if err != nil {
				return nil, "", err
			}
			existing.Name = name
			existing.AgentSecretHash = hash
			existing.LocalLMStudio = localLM
			existing.LocalBridge = localBridge
			existing.LocalPlugin = localPlugin
			existing.E2EPublicKey = e2eKey
			existing.AgentVersion = agentVersion
			existing.Services = splitServices(servicesCSV)
			existing.RevokedAt = 0
			return existing, secret, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, "", err
		}
	}

	count, err := s.CountDevices(userID)
	if err != nil {
		return nil, "", err
	}
	if maxDevices > 0 && count >= maxDevices {
		return nil, "", ErrDeviceLimit
	}

	var id string
	for attempt := 0; attempt < 6; attempt++ {
		id = slug(name) + "-" + randomSuffix(4)
		var exists int
		_ = s.db.QueryRow(`SELECT COUNT(1) FROM devices WHERE id = ?`, id).Scan(&exists)
		if exists == 0 {
			break
		}
		id = ""
	}
	if id == "" {
		return nil, "", errors.New("store: could not allocate device id")
	}

	device := &Device{
		ID:              id,
		UserID:          userID,
		Name:            name,
		AgentSecretHash: hash,
		InstanceID:      instanceID,
		LocalLMStudio:   localLM,
		LocalBridge:     localBridge,
		LocalPlugin:     localPlugin,
		E2EPublicKey:    e2eKey,
		AgentVersion:    agentVersion,
		Services:        splitServices(servicesCSV),
		CreatedAt:       now,
	}
	_, err = s.db.Exec(
		`INSERT INTO devices(id, user_id, name, agent_secret_hash, instance_id,
		 local_lmstudio, local_bridge, local_plugin, e2e_public_key,
		 agent_version, services, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		device.ID, device.UserID, device.Name, device.AgentSecretHash,
		device.InstanceID, device.LocalLMStudio, device.LocalBridge,
		device.LocalPlugin, device.E2EPublicKey, device.AgentVersion,
		servicesCSV, device.CreatedAt,
	)
	if err != nil {
		return nil, "", err
	}
	return device, secret, nil
}

func (s *Store) deviceByInstance(userID, instanceID string) (*Device, error) {
	row := s.db.QueryRow(deviceSelect+` WHERE user_id = ? AND instance_id = ?`, userID, instanceID)
	return scanDevice(row)
}

// DeviceByInstance finds a device by its globally unique instance id.
func (s *Store) DeviceByInstance(instanceID string) (*Device, error) {
	if strings.TrimSpace(instanceID) == "" {
		return nil, ErrNotFound
	}
	row := s.db.QueryRow(deviceSelect+` WHERE d.instance_id = ? ORDER BY d.created_at LIMIT 1`, instanceID)
	return scanDevice(row)
}

// SetDeviceShares replaces the active share list of a device. Removed clients
// keep a revoked row so the panel can show the history.
func (s *Store) SetDeviceShares(deviceID string, userIDs []string, createdBy string) error {
	device, err := s.DeviceByID(deviceID)
	if err != nil {
		return err
	}
	desired := make(map[string]bool, len(userIDs))
	for _, userID := range userIDs {
		if userID == "" || userID == device.UserID {
			continue
		}
		desired[userID] = true
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := nowMs()
	for userID := range desired {
		if _, err := tx.Exec(
			`INSERT INTO device_shares(device_id, user_id, created_at, created_by)
			 VALUES(?, ?, ?, ?)
			 ON CONFLICT(device_id, user_id) DO UPDATE SET revoked_at = 0,
			 created_at = excluded.created_at, created_by = excluded.created_by`,
			deviceID, userID, now, createdBy,
		); err != nil {
			return err
		}
	}
	rows, err := tx.Query(`SELECT user_id FROM device_shares WHERE device_id = ? AND revoked_at = 0`, deviceID)
	if err != nil {
		return err
	}
	var remove []string
	for rows.Next() {
		var userID string
		if err := rows.Scan(&userID); err != nil {
			rows.Close()
			return err
		}
		if !desired[userID] {
			remove = append(remove, userID)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, userID := range remove {
		if _, err := tx.Exec(`UPDATE device_shares SET revoked_at = ? WHERE device_id = ? AND user_id = ? AND revoked_at = 0`, now, deviceID, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListDeviceShares returns all share rows, including revoked ones.
func (s *Store) ListDeviceShares(deviceID string) ([]DeviceShare, error) {
	rows, err := s.db.Query(
		`SELECT ds.device_id, ds.user_id, COALESCE(u.username, ''), ds.created_at,
		 ds.created_by, ds.revoked_at
		 FROM device_shares ds LEFT JOIN users u ON u.id = ds.user_id
		 WHERE ds.device_id = ? ORDER BY ds.revoked_at, u.username COLLATE NOCASE`,
		deviceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var shares []DeviceShare
	for rows.Next() {
		var share DeviceShare
		if err := rows.Scan(&share.DeviceID, &share.UserID, &share.Username, &share.CreatedAt, &share.CreatedBy, &share.RevokedAt); err != nil {
			return nil, err
		}
		shares = append(shares, share)
	}
	return shares, rows.Err()
}

// DeviceAccess reports whether userID may use the device as owner or via an
// active share.
func (s *Store) DeviceAccess(device *Device, userID string) (bool, error) {
	if device.UserID == userID {
		return true, nil
	}
	var count int
	err := s.db.QueryRow(
		`SELECT COUNT(1) FROM device_shares WHERE device_id = ? AND user_id = ? AND revoked_at = 0`,
		device.ID, userID,
	).Scan(&count)
	return count > 0, err
}

// ListAccessibleDevices returns owned and actively shared devices.
func (s *Store) ListAccessibleDevices(userID string) ([]Device, error) {
	rows, err := s.db.Query(
		deviceSelect+` WHERE d.revoked_at = 0 AND (d.user_id = ? OR EXISTS(
			SELECT 1 FROM device_shares ds WHERE ds.device_id = d.id
			AND ds.user_id = ? AND ds.revoked_at = 0))
		 ORDER BY d.name COLLATE NOCASE`,
		userID, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var devices []Device
	for rows.Next() {
		device, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		devices = append(devices, *device)
	}
	return devices, rows.Err()
}

const deviceSelect = `SELECT d.id, d.user_id, u.username, d.name, d.agent_secret_hash,
	d.instance_id, d.local_lmstudio, d.local_bridge, d.local_plugin,
	d.e2e_public_key, d.agent_version, d.services, d.api_key, d.plugin_token,
	d.created_at, d.last_seen_at, d.revoked_at
	FROM devices d JOIN users u ON u.id = d.user_id`

func scanDevice(row rowScanner) (*Device, error) {
	var device Device
	var services string
	err := row.Scan(
		&device.ID, &device.UserID, &device.Username, &device.Name,
		&device.AgentSecretHash, &device.InstanceID, &device.LocalLMStudio,
		&device.LocalBridge, &device.LocalPlugin, &device.E2EPublicKey,
		&device.AgentVersion, &services, &device.APIKey, &device.PluginToken,
		&device.CreatedAt, &device.LastSeenAt, &device.RevokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	device.Services = splitServices(services)
	return &device, nil
}

// DeviceByID returns one device.
func (s *Store) DeviceByID(id string) (*Device, error) {
	row := s.db.QueryRow(deviceSelect+` WHERE d.id = ?`, id)
	return scanDevice(row)
}

// ListDevices returns all devices, or only those owned by userID.
func (s *Store) ListDevices(userID string) ([]Device, error) {
	query := deviceSelect
	var args []any
	if userID != "" {
		query += ` WHERE d.user_id = ?`
		args = append(args, userID)
	}
	query += ` ORDER BY d.created_at DESC`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var devices []Device
	for rows.Next() {
		device, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		devices = append(devices, *device)
	}
	return devices, rows.Err()
}

// CountDevices counts active devices of a user.
func (s *Store) CountDevices(userID string) (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM devices WHERE user_id = ? AND revoked_at = 0`, userID).Scan(&count)
	return count, err
}

// UpdateDeviceMeta stores what the agent reported on connect.
func (s *Store) UpdateDeviceMeta(id, localLM, localBridge, localPlugin, e2eKey, agentVersion, servicesCSV string) error {
	_, err := s.db.Exec(
		`UPDATE devices SET local_lmstudio = ?, local_bridge = ?, local_plugin = ?,
		 e2e_public_key = ?, agent_version = ?, services = ?, last_seen_at = ?
		 WHERE id = ?`,
		localLM, localBridge, localPlugin, e2eKey, agentVersion, servicesCSV, nowMs(), id,
	)
	return err
}

// UpdateDeviceSecrets stores owner-only tokens reported by the agent.
func (s *Store) UpdateDeviceSecrets(id, apiKey, pluginToken string) error {
	_, err := s.db.Exec(
		`UPDATE devices SET api_key = ?, plugin_token = ? WHERE id = ?`,
		strings.TrimSpace(apiKey), strings.TrimSpace(pluginToken), id,
	)
	return err
}

// RenameDevice changes the display name.
func (s *Store) RenameDevice(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("store: empty device name")
	}
	result, err := s.db.Exec(`UPDATE devices SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDeviceOwner transfers a device to another account.
func (s *Store) SetDeviceOwner(deviceID, userID string) error {
	if _, err := s.UserByID(userID); err != nil {
		return err
	}
	device, err := s.DeviceByID(deviceID)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE devices SET user_id = ? WHERE id = ?`, userID, deviceID); err != nil {
		return err
	}
	if device.UserID != userID {
		// The new owner decides who may use the server.
		if _, err := tx.Exec(`UPDATE device_shares SET revoked_at = ? WHERE device_id = ? AND revoked_at = 0`, nowMs(), deviceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RevokeDevice disables a device and all of its tokens.
func (s *Store) RevokeDevice(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE devices SET revoked_at = ? WHERE id = ?`, nowMs(), id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tokens SET revoked_at = ? WHERE device_id = ? AND revoked_at = 0`, nowMs(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// RotateAgentSecret issues a new agent secret and returns it once.
func (s *Store) RotateAgentSecret(id string) (string, error) {
	secret, err := randomToken(32)
	if err != nil {
		return "", err
	}
	result, err := s.db.Exec(`UPDATE devices SET agent_secret_hash = ? WHERE id = ?`, hashToken(secret), id)
	if err != nil {
		return "", err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return secret, nil
}

// VerifyAgent checks a device id and secret.
func (s *Store) VerifyAgent(deviceID, secret string) (*Device, error) {
	device, err := s.DeviceByID(deviceID)
	if err != nil {
		return nil, err
	}
	if device.Revoked() {
		return nil, ErrUnauthorized
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(secret)), []byte(device.AgentSecretHash)) != 1 {
		return nil, ErrUnauthorized
	}
	return device, nil
}

// ---------------------------------------------------------------- tokens

// CreateToken issues an opaque token. The plaintext value is returned once.
func (s *Store) CreateToken(userID, deviceID, kind string, ttl time.Duration, scopes []string) (string, *Token, error) {
	if kind != TokenAccess && kind != TokenRefresh && kind != TokenLegacy {
		return "", nil, errors.New("store: invalid token kind")
	}
	value, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	now := nowMs()
	var expires int64
	if ttl > 0 {
		expires = now + ttl.Milliseconds()
	}
	token := &Token{
		ID:        newID("t"),
		UserID:    userID,
		DeviceID:  deviceID,
		Kind:      kind,
		TokenHash: hashToken(value),
		Scopes:    append([]string(nil), scopes...),
		CreatedAt: now,
		ExpiresAt: expires,
	}
	_, err = s.db.Exec(
		`INSERT INTO tokens(id, user_id, device_id, kind, token_hash, scopes,
		 created_at, expires_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		token.ID, token.UserID, nullString(deviceID), token.Kind, token.TokenHash,
		strings.Join(token.Scopes, ","), token.CreatedAt, token.ExpiresAt,
	)
	if err != nil {
		return "", nil, err
	}
	return value, token, nil
}

// VerifyToken looks up an access or legacy token and its owner.
func (s *Store) VerifyToken(value string) (*Token, *User, *Device, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil, nil, ErrUnauthorized
	}
	hash := hashToken(value)
	row := s.db.QueryRow(
		`SELECT id, user_id, COALESCE(device_id, ''), kind, token_hash, scopes,
		 created_at, expires_at, last_used_at, revoked_at
		 FROM tokens WHERE token_hash = ?`, hash,
	)
	var token Token
	var scopes string
	err := row.Scan(
		&token.ID, &token.UserID, &token.DeviceID, &token.Kind, &token.TokenHash,
		&scopes, &token.CreatedAt, &token.ExpiresAt, &token.LastUsedAt,
		&token.RevokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, ErrUnauthorized
	}
	if err != nil {
		return nil, nil, nil, err
	}
	token.Scopes = splitServices(scopes)
	if token.RevokedAt > 0 {
		return nil, nil, nil, ErrUnauthorized
	}
	if token.ExpiresAt > 0 && token.ExpiresAt < nowMs() {
		return nil, nil, nil, ErrUnauthorized
	}
	user, err := s.UserByID(token.UserID)
	if err != nil || user.Disabled {
		return nil, nil, nil, ErrUnauthorized
	}
	var device *Device
	if token.DeviceID != "" {
		device, err = s.DeviceByID(token.DeviceID)
		if err != nil || device.Revoked() {
			return nil, nil, nil, ErrUnauthorized
		}
	}
	_, _ = s.db.Exec(`UPDATE tokens SET last_used_at = ? WHERE id = ?`, nowMs(), token.ID)
	return &token, user, device, nil
}

// RotateRefresh consumes a refresh token and returns a new pair.
func (s *Store) RotateRefresh(value string, accessTTL, refreshTTL time.Duration) (string, string, *User, error) {
	token, user, _, err := s.VerifyToken(value)
	if err != nil {
		return "", "", nil, err
	}
	if token.Kind != TokenRefresh {
		return "", "", nil, ErrUnauthorized
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE tokens SET revoked_at = ? WHERE id = ?`, nowMs(), token.ID); err != nil {
		return "", "", nil, err
	}
	if err := tx.Commit(); err != nil {
		return "", "", nil, err
	}
	access, _, err := s.CreateToken(user.ID, "", TokenAccess, accessTTL, nil)
	if err != nil {
		return "", "", nil, err
	}
	refresh, _, err := s.CreateToken(user.ID, "", TokenRefresh, refreshTTL, nil)
	if err != nil {
		return "", "", nil, err
	}
	return access, refresh, user, nil
}

// RevokeToken revokes one token value.
func (s *Store) RevokeToken(value string) error {
	res, err := s.db.Exec(`UPDATE tokens SET revoked_at = ? WHERE token_hash = ? AND revoked_at = 0`, nowMs(), hashToken(value))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeUserTokens revokes all tokens of a user.
func (s *Store) RevokeUserTokens(userID string) error {
	_, err := s.db.Exec(`UPDATE tokens SET revoked_at = ? WHERE user_id = ? AND revoked_at = 0`, nowMs(), userID)
	return err
}

// RevokeDeviceTokens revokes all tokens bound to a device.
func (s *Store) RevokeDeviceTokens(deviceID string) error {
	_, err := s.db.Exec(`UPDATE tokens SET revoked_at = ? WHERE device_id = ? AND revoked_at = 0`, nowMs(), deviceID)
	return err
}

// RevokeTokenByID revokes one token by its panel-visible ID.
func (s *Store) RevokeTokenByID(id string) error {
	res, err := s.db.Exec(`UPDATE tokens SET revoked_at = ? WHERE id = ? AND revoked_at = 0`, nowMs(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TokenCounts is a snapshot of token states used by the admin panel.
type TokenCounts struct {
	Active        int
	ActiveAccess  int
	ActiveRefresh int
	Expired       int
	Revoked       int
}

// TokenCounts returns token counts by state in a single query.
func (s *Store) TokenCounts() (TokenCounts, error) {
	now := nowMs()
	var counts TokenCounts
	err := s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN revoked_at = 0 AND (expires_at = 0 OR expires_at > ?) THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN kind = 'access' AND revoked_at = 0 AND (expires_at = 0 OR expires_at > ?) THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN kind = 'refresh' AND revoked_at = 0 AND (expires_at = 0 OR expires_at > ?) THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN revoked_at = 0 AND expires_at > 0 AND expires_at <= ? THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN revoked_at > 0 THEN 1 ELSE 0 END), 0)
		FROM tokens`, now, now, now, now).
		Scan(&counts.Active, &counts.ActiveAccess, &counts.ActiveRefresh, &counts.Expired, &counts.Revoked)
	return counts, err
}

// PruneTokens deletes old inactive token records. Access tokens are removed
// after accessRetention since expiry or revocation. Refresh tokens are removed
// after refreshRetention since expiry or revocation. Active tokens are never
// touched.
func (s *Store) PruneTokens(accessRetention, refreshRetention time.Duration) (int64, error) {
	if accessRetention < 0 {
		accessRetention = 0
	}
	if refreshRetention < 0 {
		refreshRetention = 0
	}
	now := nowMs()
	accessCutoff := now - accessRetention.Milliseconds()
	refreshCutoff := now - refreshRetention.Milliseconds()
	res, err := s.db.Exec(`DELETE FROM tokens WHERE
		(kind IN ('access', 'legacy') AND (
			(revoked_at > 0 AND revoked_at <= ?) OR
			(revoked_at = 0 AND expires_at > 0 AND expires_at <= ?)
		)) OR
		(kind = 'refresh' AND (
			(revoked_at > 0 AND revoked_at <= ?) OR
			(revoked_at = 0 AND expires_at > 0 AND expires_at <= ?)
		))`, accessCutoff, accessCutoff, refreshCutoff, refreshCutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListTokens returns token metadata with display names, newest first.
func (s *Store) ListTokens(f TokenFilter) ([]TokenRow, int, error) {
	where := []string{"1=1"}
	var args []any
	if f.UserID != "" {
		where = append(where, "t.user_id = ?")
		args = append(args, f.UserID)
	}
	if f.DeviceID != "" {
		where = append(where, "t.device_id = ?")
		args = append(args, f.DeviceID)
	}
	if f.Kind != "" {
		where = append(where, "t.kind = ?")
		args = append(args, f.Kind)
	}
	if query := strings.TrimSpace(f.Query); query != "" {
		like := "%" + query + "%"
		where = append(where, "(t.id LIKE ? OR u.username LIKE ? OR d.name LIKE ? OR t.scopes LIKE ?)")
		args = append(args, like, like, like, like)
	}
	now := nowMs()
	switch f.State {
	case "active":
		where = append(where, "t.revoked_at = 0 AND (t.expires_at = 0 OR t.expires_at > ?)")
		args = append(args, now)
	case "expired":
		where = append(where, "t.revoked_at = 0 AND t.expires_at > 0 AND t.expires_at <= ?")
		args = append(args, now)
	case "revoked":
		where = append(where, "t.revoked_at > 0")
	}
	from := ` FROM tokens t
		LEFT JOIN users u ON u.id = t.user_id
		LEFT JOIN devices d ON d.id = t.device_id
		WHERE ` + strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRow(`SELECT COUNT(1)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.Query(
		`SELECT t.id, t.user_id, COALESCE(u.username, ''), COALESCE(t.device_id, ''),
		 COALESCE(d.name, ''), t.kind, t.scopes, t.created_at, t.expires_at,
		 t.last_used_at, t.revoked_at`+from+`
		 ORDER BY t.created_at DESC, t.id DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var tokens []TokenRow
	for rows.Next() {
		var token TokenRow
		var scopes string
		err := rows.Scan(
			&token.ID, &token.UserID, &token.Username, &token.DeviceID,
			&token.DeviceName, &token.Kind, &scopes, &token.CreatedAt,
			&token.ExpiresAt, &token.LastUsedAt, &token.RevokedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		token.Scopes = splitServices(scopes)
		tokens = append(tokens, token)
	}
	return tokens, total, rows.Err()
}

// DeleteRevokedDevice permanently removes a revoked device. Its tokens are
// removed by the foreign key cascade.
func (s *Store) DeleteRevokedDevice(id string) error {
	res, err := s.db.Exec(`DELETE FROM devices WHERE id = ? AND revoked_at > 0`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------- pairing

const pairingAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func normalizePairingCode(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	replacer := strings.NewReplacer("-", "", " ", "", "_", "")
	return replacer.Replace(value)
}

func randomPairingCode() (string, error) {
	buf := make([]byte, 10)
	random := make([]byte, 10)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	for i := range buf {
		buf[i] = pairingAlphabet[int(random[i])%len(pairingAlphabet)]
	}
	return string(buf[:5]) + "-" + string(buf[5:]), nil
}

// CreatePairingCode issues a one-time code for a client. Previous unused codes
// of the same client are invalidated.
func (s *Store) CreatePairingCode(userID string, ttl time.Duration) (string, int64, error) {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	code, err := randomPairingCode()
	if err != nil {
		return "", 0, err
	}
	now := nowMs()
	expires := now + ttl.Milliseconds()
	if _, err := s.db.Exec(`UPDATE pairing_codes SET used_at = ? WHERE user_id = ? AND used_at = 0`, now, userID); err != nil {
		return "", 0, err
	}
	_, err = s.db.Exec(
		`INSERT INTO pairing_codes(id, user_id, code_hash, created_at, expires_at)
		 VALUES(?, ?, ?, ?, ?)`,
		newID("p"), userID, hashToken(normalizePairingCode(code)), now, expires,
	)
	if err != nil {
		return "", 0, err
	}
	return code, expires, nil
}

// ConsumePairingCode validates and burns a one-time code.
func (s *Store) ConsumePairingCode(code string) (*User, error) {
	normalized := normalizePairingCode(code)
	if normalized == "" {
		return nil, ErrUnauthorized
	}
	var id, userID string
	var expires, used int64
	err := s.db.QueryRow(
		`SELECT id, user_id, expires_at, used_at FROM pairing_codes WHERE code_hash = ?`,
		hashToken(normalized),
	).Scan(&id, &userID, &expires, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if used > 0 || expires < nowMs() {
		return nil, ErrUnauthorized
	}
	res, err := s.db.Exec(`UPDATE pairing_codes SET used_at = ? WHERE id = ? AND used_at = 0`, nowMs(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrUnauthorized
	}
	return s.UserByID(userID)
}

// ---------------------------------------------------------------- sessions

// CreateSession starts a browser session for the panel.
func (s *Store) CreateSession(userID string, ttl time.Duration) (string, string, error) {
	value, err := randomToken(32)
	if err != nil {
		return "", "", err
	}
	csrf, err := randomToken(24)
	if err != nil {
		return "", "", err
	}
	now := nowMs()
	_, err = s.db.Exec(
		`INSERT INTO sessions(id, user_id, token_hash, csrf, created_at, expires_at)
		 VALUES(?, ?, ?, ?, ?, ?)`,
		newID("s"), userID, hashToken(value), csrf, now, now+ttl.Milliseconds(),
	)
	if err != nil {
		return "", "", err
	}
	return value, csrf, nil
}

// VerifySession resolves a panel cookie.
func (s *Store) VerifySession(value string) (*Session, *User, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil, ErrUnauthorized
	}
	row := s.db.QueryRow(
		`SELECT id, user_id, token_hash, csrf, created_at, expires_at, last_used_at
		 FROM sessions WHERE token_hash = ?`, hashToken(value),
	)
	var session Session
	err := row.Scan(&session.ID, &session.UserID, &session.TokenHash, &session.CSRF, &session.CreatedAt, &session.ExpiresAt, &session.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrUnauthorized
	}
	if err != nil {
		return nil, nil, err
	}
	if session.ExpiresAt < nowMs() {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE id = ?`, session.ID)
		return nil, nil, ErrUnauthorized
	}
	user, err := s.UserByID(session.UserID)
	if err != nil || user.Disabled {
		return nil, nil, ErrUnauthorized
	}
	_, _ = s.db.Exec(`UPDATE sessions SET last_used_at = ? WHERE id = ?`, nowMs(), session.ID)
	return &session, user, nil
}

// DeleteSession logs out one panel session.
func (s *Store) DeleteSession(value string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hashToken(value))
	return err
}

// ---------------------------------------------------------------- audit/settings

// Audit appends one journal entry.
func (s *Store) Audit(userID, action, target, ip string) {
	_, _ = s.db.Exec(
		`INSERT INTO audit(ts, user_id, action, target, ip) VALUES(?, ?, ?, ?, ?)`,
		nowMs(), userID, action, target, ip,
	)
}

// ListAudit returns the newest entries first.
func (s *Store) ListAudit(limit int) ([]AuditEntry, error) {
	entries, _, err := s.ListAuditFiltered(AuditFilter{Limit: limit})
	return entries, err
}

// ListAuditFiltered returns matching journal entries newest first together with
// the total number of matches.
func (s *Store) ListAuditFiltered(f AuditFilter) ([]AuditEntry, int, error) {
	where := []string{"1=1"}
	var args []any
	if f.UserID != "" {
		where = append(where, "a.user_id = ?")
		args = append(args, f.UserID)
	}
	if f.Action != "" {
		where = append(where, "a.action = ?")
		args = append(args, f.Action)
	}
	if query := strings.TrimSpace(f.Query); query != "" {
		like := "%" + query + "%"
		where = append(where, "(u.username LIKE ? OR a.action LIKE ? OR a.target LIKE ? OR a.ip LIKE ?)")
		args = append(args, like, like, like, like)
	}
	if f.From > 0 {
		where = append(where, "a.ts >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "a.ts <= ?")
		args = append(args, f.To)
	}
	from := ` FROM audit a LEFT JOIN users u ON u.id = a.user_id WHERE ` +
		strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRow(`SELECT COUNT(1)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit == 0 {
		limit = 100
	}
	if limit > 500 && limit != -1 {
		limit = 500
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	query := `SELECT a.id, a.ts, a.user_id, COALESCE(u.username, ''), a.action, a.target, a.ip` +
		from + ` ORDER BY a.id DESC`
	queryArgs := args
	if limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		queryArgs = append(queryArgs, limit, offset)
	}
	rows, err := s.db.Query(query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var entries []AuditEntry
	for rows.Next() {
		var entry AuditEntry
		if err := rows.Scan(&entry.ID, &entry.TS, &entry.UserID, &entry.Username, &entry.Action, &entry.Target, &entry.IP); err != nil {
			return nil, 0, err
		}
		entries = append(entries, entry)
	}
	return entries, total, rows.Err()
}

// AuditActions lists distinct action names for filter dropdowns.
func (s *Store) AuditActions() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT action FROM audit ORDER BY action`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			return nil, err
		}
		actions = append(actions, action)
	}
	return actions, rows.Err()
}

// Setting returns a stored value.
func (s *Store) Setting(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetSetting writes a value.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO settings(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}

// ---------------------------------------------------------------- migration

// ImportLegacy migrates devices from relay.json into the database. It reuses
// the existing secrets so agents and apps keep working.
func (s *Store) ImportLegacy(ownerID string, devices map[string]LegacyDevice) error {
	for id, legacy := range devices {
		if id == "" || legacy.AgentSecret == "" || legacy.AccessToken == "" {
			continue
		}
		var exists int
		if err := s.db.QueryRow(`SELECT COUNT(1) FROM devices WHERE id = ?`, id).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		now := nowMs()
		_, err := s.db.Exec(
			`INSERT INTO devices(id, user_id, name, agent_secret_hash, services, created_at)
			 VALUES(?, ?, ?, ?, ?, ?)`,
			id, ownerID, id, hashToken(legacy.AgentSecret), strings.Join(legacy.Services, ","), now,
		)
		if err != nil {
			return err
		}
		tokenID := newID("t")
		_, err = s.db.Exec(
			`INSERT INTO tokens(id, user_id, device_id, kind, token_hash, scopes, created_at)
			 VALUES(?, ?, ?, ?, ?, '', ?)`,
			tokenID, ownerID, id, TokenLegacy, hashToken(legacy.AccessToken), now,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- helpers

func newID(prefix string) string {
	value, err := randomToken(12)
	if err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + value
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashToken(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var memory uint32
	var timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func nullString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func splitServices(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := parts[:0]
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func slug(value string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(value) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 24 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "device"
	}
	return out
}

func randomSuffix(n int) string {
	value, err := randomToken(n)
	if err != nil {
		return "0000"
	}
	value = strings.ToLower(value)
	value = strings.NewReplacer("-", "", "_", "").Replace(value)
	if len(value) > 6 {
		value = value[:6]
	}
	return value
}

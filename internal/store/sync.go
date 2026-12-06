package store

import (
	"database/sql"
	"errors"
	"strings"
	"sync"
)

// Sync-specific errors.
var (
	ErrSyncQuota         = errors.New("store: sync quota exceeded")
	ErrSyncDeviceRevoked = errors.New("store: sync device revoked")
	ErrSyncDeviceLimit   = errors.New("store: too many sync devices")
)

// syncWriteMu serialises quota and sequence calculations. SQLite would
// serialise the writes anyway, but the read-then-write steps need one lock.
var syncWriteMu sync.Mutex

const maxSyncDevicesPerUser = 20

// SyncDevice is an app installation that participates in chat sync.
type SyncDevice struct {
	ID         string
	UserID     string
	Name       string
	PublicKey  string
	CreatedAt  int64
	LastSeenAt int64
	RevokedAt  int64
	HasKey     bool
}

func (d SyncDevice) Revoked() bool { return d.RevokedAt > 0 }

// SyncEnvelope is an account key encrypted for one device.
type SyncEnvelope struct {
	ID             string
	UserID         string
	TargetDeviceID string
	SenderDeviceID string
	Epoch          int
	WrappedKey     string
	CreatedAt      int64
}

// SyncRecord is one device's encrypted version of a chat.
type SyncRecord struct {
	UserID     string
	ChatID     string
	DeviceID   string
	Revision   int64
	Deleted    bool
	Ciphertext []byte
	UpdatedAt  int64
	Seq        int64
}

// SyncBlob is one encrypted attachment.
type SyncBlob struct {
	ID         string
	Size       int64
	CreatedAt  int64
	LastSeenAt int64
}

// RegisterSyncDevice creates or updates an app installation. A revoked device
// cannot be registered again; the client generates a new installation ID.
func (s *Store) RegisterSyncDevice(userID, id, name, publicKey string) (*SyncDevice, error) {
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	publicKey = strings.TrimSpace(publicKey)
	if id == "" || publicKey == "" {
		return nil, errors.New("store: sync device id and key are required")
	}
	if name == "" {
		name = "Устройство"
	}
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	now := nowMs()

	syncWriteMu.Lock()
	defer syncWriteMu.Unlock()

	var owner string
	var revoked int64
	err := s.db.QueryRow(`SELECT user_id, revoked_at FROM sync_devices WHERE id = ?`, id).
		Scan(&owner, &revoked)
	if err == nil {
		if owner != userID {
			return nil, ErrConflict
		}
		if revoked > 0 {
			return nil, ErrSyncDeviceRevoked
		}
		_, err = s.db.Exec(`UPDATE sync_devices SET name = ?, public_key = ?, last_seen_at = ? WHERE id = ?`,
			name, publicKey, now, id)
	} else {
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(1) FROM sync_devices WHERE user_id = ? AND revoked_at = 0`, userID).
			Scan(&count); err != nil {
			return nil, err
		}
		if count >= maxSyncDevicesPerUser {
			return nil, ErrSyncDeviceLimit
		}
		_, err = s.db.Exec(`INSERT INTO sync_devices(id, user_id, name, public_key, created_at, last_seen_at)
			VALUES(?, ?, ?, ?, ?, ?)`, id, userID, name, publicKey, now, now)
	}
	if err != nil {
		return nil, err
	}
	return s.syncDevice(userID, id)
}

// ListSyncDevices returns active and revoked installations for an account.
func (s *Store) ListSyncDevices(userID string) ([]SyncDevice, error) {
	rows, err := s.db.Query(`SELECT d.id, d.user_id, d.name, d.public_key, d.created_at,
		d.last_seen_at, d.revoked_at,
		EXISTS(SELECT 1 FROM sync_envelopes e WHERE e.user_id = d.user_id AND e.target_device_id = d.id)
		FROM sync_devices d WHERE d.user_id = ? ORDER BY d.created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncDevice
	for rows.Next() {
		var d SyncDevice
		var hasKey int
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.PublicKey, &d.CreatedAt,
			&d.LastSeenAt, &d.RevokedAt, &hasKey); err != nil {
			return nil, err
		}
		d.HasKey = hasKey != 0
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) syncDevice(userID, id string) (*SyncDevice, error) {
	var d SyncDevice
	var hasKey int
	err := s.db.QueryRow(`SELECT d.id, d.user_id, d.name, d.public_key, d.created_at,
		d.last_seen_at, d.revoked_at,
		EXISTS(SELECT 1 FROM sync_envelopes e WHERE e.user_id = d.user_id AND e.target_device_id = d.id)
		FROM sync_devices d WHERE d.user_id = ? AND d.id = ?`, userID, id).
		Scan(&d.ID, &d.UserID, &d.Name, &d.PublicKey, &d.CreatedAt,
			&d.LastSeenAt, &d.RevokedAt, &hasKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.HasKey = hasKey != 0
	return &d, nil
}

// RevokeSyncDevice stops a device from receiving new keys.
func (s *Store) RevokeSyncDevice(userID, id string) error {
	res, err := s.db.Exec(`UPDATE sync_devices SET revoked_at = ?
		WHERE id = ? AND user_id = ? AND revoked_at = 0`, nowMs(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, _ = s.db.Exec(`DELETE FROM sync_envelopes WHERE user_id = ? AND target_device_id = ?`, userID, id)
	return nil
}

// SaveSyncEnvelope stores a key grant from one device to another.
func (s *Store) SaveSyncEnvelope(userID, targetID, senderID string, epoch int, wrappedKey string) error {
	if targetID == "" || senderID == "" || wrappedKey == "" {
		return errors.New("store: incomplete sync envelope")
	}
	if epoch <= 0 {
		epoch = 1
	}
	for _, deviceID := range []string{targetID, senderID} {
		device, err := s.syncDevice(userID, deviceID)
		if err != nil {
			return err
		}
		if device.Revoked() {
			return ErrSyncDeviceRevoked
		}
	}
	_, err := s.db.Exec(`INSERT INTO sync_envelopes(id, user_id, target_device_id,
		sender_device_id, epoch, wrapped_key, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, target_device_id, epoch) DO UPDATE SET
			sender_device_id = excluded.sender_device_id,
			wrapped_key = excluded.wrapped_key,
			created_at = excluded.created_at`,
		newID("se"), userID, targetID, senderID, epoch, wrappedKey, nowMs())
	return err
}

// ListSyncEnvelopes returns keys granted to one device.
func (s *Store) ListSyncEnvelopes(userID, targetID string) ([]SyncEnvelope, error) {
	rows, err := s.db.Query(`SELECT id, user_id, target_device_id, sender_device_id,
		epoch, wrapped_key, created_at FROM sync_envelopes
		WHERE user_id = ? AND target_device_id = ? ORDER BY epoch DESC, created_at DESC`,
		userID, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncEnvelope
	for rows.Next() {
		var e SyncEnvelope
		if err := rows.Scan(&e.ID, &e.UserID, &e.TargetDeviceID, &e.SenderDeviceID,
			&e.Epoch, &e.WrappedKey, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// UpsertSyncRecord stores the latest revision of one chat from one device.
// A stale revision is ignored and the current sequence is returned.
func (s *Store) UpsertSyncRecord(record SyncRecord) (SyncRecord, error) {
	record.ChatID = strings.TrimSpace(record.ChatID)
	record.DeviceID = strings.TrimSpace(record.DeviceID)
	if record.ChatID == "" || record.DeviceID == "" {
		return record, errors.New("store: sync record ids are required")
	}
	if record.Ciphertext == nil {
		record.Ciphertext = []byte{}
	}
	device, err := s.syncDevice(record.UserID, record.DeviceID)
	if err != nil {
		return record, err
	}
	if device.Revoked() {
		return record, ErrSyncDeviceRevoked
	}

	syncWriteMu.Lock()
	defer syncWriteMu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return record, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentRevision, currentSeq int64
	err = tx.QueryRow(`SELECT revision, seq FROM sync_records
		WHERE user_id = ? AND chat_id = ? AND device_id = ?`,
		record.UserID, record.ChatID, record.DeviceID).Scan(&currentRevision, &currentSeq)
	if err == nil {
		if record.Revision <= currentRevision {
			return SyncRecord{Revision: currentRevision, Seq: currentSeq}, nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return record, err
	}
	var seq int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM sync_records WHERE user_id = ?`,
		record.UserID).Scan(&seq); err != nil {
		return record, err
	}
	deleted := 0
	if record.Deleted {
		deleted = 1
	}
	record.Seq = seq
	record.UpdatedAt = nowMs()
	_, err = tx.Exec(`INSERT INTO sync_records(user_id, chat_id, device_id, revision,
		deleted, ciphertext, updated_at, seq) VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, chat_id, device_id) DO UPDATE SET
			revision = excluded.revision,
			deleted = excluded.deleted,
			ciphertext = excluded.ciphertext,
			updated_at = excluded.updated_at,
			seq = excluded.seq`,
		record.UserID, record.ChatID, record.DeviceID, record.Revision, deleted,
		record.Ciphertext, record.UpdatedAt, record.Seq)
	if err != nil {
		return record, err
	}
	if err := tx.Commit(); err != nil {
		return record, err
	}
	return record, nil
}

// ListSyncRecords returns records changed after since, ordered by sequence.
func (s *Store) ListSyncRecords(userID string, since int64, limit int) ([]SyncRecord, int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT user_id, chat_id, device_id, revision, deleted,
		ciphertext, updated_at, seq FROM sync_records
		WHERE user_id = ? AND seq > ? ORDER BY seq LIMIT ?`, userID, since, limit)
	if err != nil {
		return nil, since, err
	}
	defer rows.Close()
	var out []SyncRecord
	next := since
	for rows.Next() {
		var r SyncRecord
		var deleted int
		if err := rows.Scan(&r.UserID, &r.ChatID, &r.DeviceID, &r.Revision, &deleted,
			&r.Ciphertext, &r.UpdatedAt, &r.Seq); err != nil {
			return nil, since, err
		}
		r.Deleted = deleted != 0
		if r.Seq > next {
			next = r.Seq
		}
		out = append(out, r)
	}
	return out, next, rows.Err()
}

// SaveSyncBlob stores an encrypted attachment once. Repeated uploads only
// refresh its last-seen timestamp.
func (s *Store) SaveSyncBlob(userID, id string, data []byte, maxTotal int64) error {
	if id == "" || len(data) == 0 {
		return errors.New("store: empty sync blob")
	}
	syncWriteMu.Lock()
	defer syncWriteMu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var size int64
	err = tx.QueryRow(`SELECT size FROM sync_blobs WHERE user_id = ? AND id = ?`, userID, id).Scan(&size)
	if err == nil {
		_, err = tx.Exec(`UPDATE sync_blobs SET last_seen_at = ? WHERE user_id = ? AND id = ?`,
			nowMs(), userID, id)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var total int64
	if err := tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM sync_blobs WHERE user_id = ?`, userID).
		Scan(&total); err != nil {
		return err
	}
	if maxTotal > 0 && total+int64(len(data)) > maxTotal {
		return ErrSyncQuota
	}
	now := nowMs()
	if _, err := tx.Exec(`INSERT INTO sync_blobs(user_id, id, size, ciphertext, created_at, last_seen_at)
		VALUES(?, ?, ?, ?, ?, ?)`, userID, id, len(data), data, now, now); err != nil {
		return err
	}
	return tx.Commit()
}

// SyncBlob returns an encrypted attachment and updates its last-seen time.
func (s *Store) SyncBlob(userID, id string) ([]byte, int64, error) {
	var data []byte
	var size int64
	err := s.db.QueryRow(`SELECT ciphertext, size FROM sync_blobs WHERE user_id = ? AND id = ?`,
		userID, id).Scan(&data, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	_, _ = s.db.Exec(`UPDATE sync_blobs SET last_seen_at = ? WHERE user_id = ? AND id = ?`,
		nowMs(), userID, id)
	return data, size, nil
}

// SyncUsage reports the number of blobs and their total size.
func (s *Store) SyncUsage(userID string) (int, int64, error) {
	var count int
	var total int64
	err := s.db.QueryRow(`SELECT COUNT(1), COALESCE(SUM(size), 0) FROM sync_blobs WHERE user_id = ?`, userID).
		Scan(&count, &total)
	return count, total, err
}

package relay

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/creator-mine/lm-chat/tools/lm-relay/internal/store"
)

const (
	maxSyncRecordBytes       = 4 << 20
	maxSyncRecordsPerRequest = 100
	maxSyncEnvelopeBytes     = 4096
	maxSyncDeviceNameRunes   = 80
)

var (
	syncDeviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{6,64}$`)
	syncRecordIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	syncBlobIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)
)

type syncDeviceInput struct {
	DeviceID  string `json:"device_id"`
	Name      string `json:"name"`
	PublicKey string `json:"public_key"`
}

type syncKeyInput struct {
	TargetDeviceID string `json:"target_device_id"`
	SenderDeviceID string `json:"sender_device_id"`
	Epoch          int    `json:"epoch"`
	WrappedKey     string `json:"wrapped_key"`
}

type syncRecordInput struct {
	ChatID     string `json:"chat_id"`
	DeviceID   string `json:"device_id"`
	Revision   int64  `json:"revision"`
	Deleted    bool   `json:"deleted"`
	Ciphertext string `json:"ciphertext"`
}

type syncRecordsInput struct {
	Records []syncRecordInput `json:"records"`
}

type syncRecordOutput struct {
	ChatID     string `json:"chat_id"`
	DeviceID   string `json:"device_id"`
	Revision   int64  `json:"revision"`
	Deleted    bool   `json:"deleted"`
	Ciphertext string `json:"ciphertext"`
	Seq        int64  `json:"seq"`
}

func (s *Server) syncUser(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	token, user, _, err := s.store.VerifyToken(bearer(r.Header.Get("Authorization")))
	if err != nil || token.Kind != store.TokenAccess {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return nil, false
	}
	return user, true
}

func (s *Server) handleSyncDevices(w http.ResponseWriter, r *http.Request) {
	user, ok := s.syncUser(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		devices, err := s.store.ListSyncDevices(user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list sync devices"})
			return
		}
		out := make([]map[string]any, 0, len(devices))
		for _, d := range devices {
			out = append(out, map[string]any{
				"id":           d.ID,
				"name":         d.Name,
				"public_key":   d.PublicKey,
				"created_at":   d.CreatedAt,
				"last_seen_at": d.LastSeenAt,
				"revoked":      d.Revoked(),
				"has_key":      d.HasKey,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "devices": out})
	case http.MethodPost:
		var input syncDeviceInput
		if err := decodeJSON(r, &input, 32<<10); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		input.DeviceID = strings.TrimSpace(input.DeviceID)
		input.Name = strings.TrimSpace(input.Name)
		input.PublicKey = strings.TrimSpace(input.PublicKey)
		if !syncDeviceIDPattern.MatchString(input.DeviceID) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device id"})
			return
		}
		key, err := base64.StdEncoding.DecodeString(input.PublicKey)
		if err != nil || len(key) != 32 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid public key"})
			return
		}
		if len([]rune(input.Name)) > maxSyncDeviceNameRunes {
			input.Name = string([]rune(input.Name)[:maxSyncDeviceNameRunes])
		}
		device, err := s.store.RegisterSyncDevice(user.ID, input.DeviceID, input.Name, input.PublicKey)
		if err != nil {
			s.writeSyncError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "device": map[string]any{
			"id": device.ID, "name": device.Name, "has_key": device.HasKey,
		}})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleSyncDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	user, ok := s.syncUser(w, r)
	if !ok {
		return
	}
	var input struct {
		DeviceID string `json:"device_id"`
	}
	if err := decodeJSON(r, &input, 16<<10); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.store.RevokeSyncDevice(user.ID, input.DeviceID); err != nil {
		s.writeSyncError(w, err)
		return
	}
	s.store.Audit(user.ID, "sync.device.revoke", input.DeviceID, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncKey(w http.ResponseWriter, r *http.Request) {
	user, ok := s.syncUser(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		target := strings.TrimSpace(r.URL.Query().Get("device"))
		if !syncDeviceIDPattern.MatchString(target) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device id"})
			return
		}
		envelopes, err := s.store.ListSyncEnvelopes(user.ID, target)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load keys"})
			return
		}
		out := make([]map[string]any, 0, len(envelopes))
		for _, envelope := range envelopes {
			out = append(out, map[string]any{
				"sender_device_id": envelope.SenderDeviceID,
				"epoch":            envelope.Epoch,
				"wrapped_key":      envelope.WrappedKey,
				"created_at":       envelope.CreatedAt,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "envelopes": out})
	case http.MethodPost:
		var input syncKeyInput
		if err := decodeJSON(r, &input, 16<<10); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if !syncDeviceIDPattern.MatchString(input.TargetDeviceID) ||
			!syncDeviceIDPattern.MatchString(input.SenderDeviceID) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device id"})
			return
		}
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(input.WrappedKey))
		if err != nil || len(key) == 0 || len(key) > maxSyncEnvelopeBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid wrapped key"})
			return
		}
		if err := s.store.SaveSyncEnvelope(user.ID, input.TargetDeviceID,
			input.SenderDeviceID, input.Epoch, strings.TrimSpace(input.WrappedKey)); err != nil {
			s.writeSyncError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleSyncChanges(w http.ResponseWriter, r *http.Request) {
	user, ok := s.syncUser(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		if since < 0 {
			since = 0
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		records, next, err := s.store.ListSyncRecords(user.ID, since, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load changes"})
			return
		}
		out := make([]syncRecordOutput, 0, len(records))
		for _, record := range records {
			out = append(out, syncRecordOutput{
				ChatID:     record.ChatID,
				DeviceID:   record.DeviceID,
				Revision:   record.Revision,
				Deleted:    record.Deleted,
				Ciphertext: base64.StdEncoding.EncodeToString(record.Ciphertext),
				Seq:        record.Seq,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "records": out, "next": next})
	case http.MethodPost:
		var input syncRecordsInput
		if err := decodeJSON(r, &input, 8<<20); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if len(input.Records) == 0 || len(input.Records) > maxSyncRecordsPerRequest {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid record count"})
			return
		}
		var next int64
		for _, item := range input.Records {
			if !syncRecordIDPattern.MatchString(item.ChatID) ||
				!syncDeviceIDPattern.MatchString(item.DeviceID) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid record id"})
				return
			}
			var ciphertext []byte
			if !item.Deleted {
				var err error
				ciphertext, err = base64.StdEncoding.DecodeString(item.Ciphertext)
				if err != nil || len(ciphertext) == 0 {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid ciphertext"})
					return
				}
				if len(ciphertext) > maxSyncRecordBytes {
					writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "record too large"})
					return
				}
			}
			record := store.SyncRecord{
				UserID:     user.ID,
				ChatID:     item.ChatID,
				DeviceID:   item.DeviceID,
				Revision:   item.Revision,
				Deleted:    item.Deleted,
				Ciphertext: ciphertext,
			}
			saved, err := s.store.UpsertSyncRecord(record)
			if err != nil {
				s.writeSyncError(w, err)
				return
			}
			if saved.Seq > next {
				next = saved.Seq
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "next": next})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleSyncBlob(w http.ResponseWriter, r *http.Request) {
	user, ok := s.syncUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/sync/blobs/")
	if !syncBlobIDPattern.MatchString(id) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid blob id"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		data, _, err := s.store.SyncBlob(user.ID, id)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "blob not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load blob"})
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	case http.MethodPut:
		limit := s.cfg.SyncMaxBlobBytes
		data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read blob"})
			return
		}
		if int64(len(data)) > limit {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "blob too large"})
			return
		}
		if len(data) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty blob"})
			return
		}
		if err := s.store.SaveSyncBlob(user.ID, id, data, s.cfg.SyncMaxBytes); err != nil {
			if errors.Is(err, store.ErrSyncQuota) {
				writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": "sync storage is full"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save blob"})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "size": len(data)})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := s.syncUser(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	blobs, bytes, err := s.store.SyncUsage(user.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load sync status"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"usage": map[string]any{
			"blobs": blobs,
			"bytes": bytes,
		},
	})
}

func (s *Server) writeSyncError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	case errors.Is(err, store.ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "sync device belongs to another account"})
	case errors.Is(err, store.ErrSyncDeviceRevoked):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "sync device is revoked"})
	case errors.Is(err, store.ErrSyncDeviceLimit):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "too many sync devices"})
	case errors.Is(err, store.ErrSyncQuota):
		writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": "sync storage is full"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "sync request failed"})
	}
}

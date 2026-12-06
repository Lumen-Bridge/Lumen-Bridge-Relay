package store

import (
	"errors"
	"testing"
)

func TestSyncDevicesAndEnvelopes(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	keyA := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	keyB := "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB="
	a, err := st.RegisterSyncDevice(user.ID, "device-a", "Ноутбук", keyA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RegisterSyncDevice(user.ID, "device-b", "Телефон", keyB); err != nil {
		t.Fatal(err)
	}
	devices, err := st.ListSyncDevices(user.ID)
	if err != nil || len(devices) != 2 {
		t.Fatalf("devices: %v %d", err, len(devices))
	}
	if devices[0].HasKey || devices[0].Name != "Ноутбук" {
		t.Fatalf("unexpected first device: %+v", devices[0])
	}

	if err := st.SaveSyncEnvelope(user.ID, "device-b", a.ID, 1, "d3JhcHBlZA=="); err != nil {
		t.Fatal(err)
	}
	devices, _ = st.ListSyncDevices(user.ID)
	for _, device := range devices {
		if device.ID == "device-b" && !device.HasKey {
			t.Fatal("device-b should have a key envelope")
		}
	}
	envelopes, err := st.ListSyncEnvelopes(user.ID, "device-b")
	if err != nil || len(envelopes) != 1 || envelopes[0].SenderDeviceID != "device-a" {
		t.Fatalf("envelopes: %v %+v", err, envelopes)
	}

	if err := st.RevokeSyncDevice(user.ID, "device-b"); err != nil {
		t.Fatal(err)
	}
	if envelopes, _ := st.ListSyncEnvelopes(user.ID, "device-b"); len(envelopes) != 0 {
		t.Fatalf("envelopes were not removed: %+v", envelopes)
	}
	if _, err := st.RegisterSyncDevice(user.ID, "device-b", "Телефон", keyB); !errors.Is(err, ErrSyncDeviceRevoked) {
		t.Fatalf("revoked device re-registered: %v", err)
	}
}

func TestSyncRecordsUseMonotonicSequence(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RegisterSyncDevice(user.ID, "device-a", "Ноутбук", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="); err != nil {
		t.Fatal(err)
	}
	first, err := st.UpsertSyncRecord(SyncRecord{
		UserID: user.ID, ChatID: "chat-1", DeviceID: "device-a",
		Revision: 100, Ciphertext: []byte("first"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq <= 0 {
		t.Fatalf("bad first sequence: %+v", first)
	}
	stale, err := st.UpsertSyncRecord(SyncRecord{
		UserID: user.ID, ChatID: "chat-1", DeviceID: "device-a",
		Revision: 100, Ciphertext: []byte("stale"),
	})
	if err != nil || stale.Seq != first.Seq {
		t.Fatalf("stale record: %v %+v", err, stale)
	}
	second, err := st.UpsertSyncRecord(SyncRecord{
		UserID: user.ID, ChatID: "chat-1", DeviceID: "device-a",
		Revision: 200, Ciphertext: []byte("second"),
	})
	if err != nil || second.Seq <= first.Seq {
		t.Fatalf("second record: %v %+v", err, second)
	}
	records, next, err := st.ListSyncRecords(user.ID, 0, 10)
	if err != nil || len(records) != 1 || records[0].Revision != 200 || next != second.Seq {
		t.Fatalf("records: %v %+v next=%d", err, records, next)
	}
	records, next, err = st.ListSyncRecords(user.ID, first.Seq, 10)
	if err != nil || len(records) != 1 || records[0].Revision != 200 || next != second.Seq {
		t.Fatalf("records after first: %v %+v next=%d", err, records, next)
	}
	if records, _, _ := st.ListSyncRecords(user.ID, second.Seq, 10); len(records) != 0 {
		t.Fatalf("records after latest: %+v", records)
	}

	deleted, err := st.UpsertSyncRecord(SyncRecord{
		UserID: user.ID, ChatID: "chat-1", DeviceID: "device-a",
		Revision: 300, Deleted: true,
	})
	if err != nil || !deleted.Deleted || deleted.Seq <= second.Seq {
		t.Fatalf("tombstone: %v %+v", err, deleted)
	}
}

func TestSyncBlobsAndQuota(t *testing.T) {
	st := newTestStore(t)
	user, _, err := st.CreateUser("alice", "password-123", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSyncBlob(user.ID, "blob-1", []byte("hello"), 100); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSyncBlob(user.ID, "blob-1", []byte("hello"), 100); err != nil {
		t.Fatalf("duplicate blob: %v", err)
	}
	blob, size, err := st.SyncBlob(user.ID, "blob-1")
	if err != nil || string(blob) != "hello" || size != 5 {
		t.Fatalf("blob: %v %q %d", err, blob, size)
	}
	count, total, err := st.SyncUsage(user.ID)
	if err != nil || count != 1 || total != 5 {
		t.Fatalf("usage: %v %d %d", err, count, total)
	}
	if err := st.SaveSyncBlob(user.ID, "blob-2", make([]byte, 96), 100); !errors.Is(err, ErrSyncQuota) {
		t.Fatalf("quota error: %v", err)
	}
	if _, _, err := st.SyncBlob(user.ID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing blob: %v", err)
	}
}

package ethol

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStateManagerPendingSubmissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	sm, err := NewStateManager(path)
	if err != nil {
		t.Fatal(err)
	}

	p := PendingSubmission{Key: "k1", CourseNomor: 5, CourseName: "Algo", Dosen: "Dr"}
	if err := sm.AddPending(p); err != nil {
		t.Fatal(err)
	}
	// Re-adding with zero attempts must not reset the original timestamp.
	if err := sm.AddPending(p); err != nil {
		t.Fatal(err)
	}
	list := sm.Pending()
	if len(list) != 1 || list[0].Key != "k1" {
		t.Fatalf("pending = %+v", list)
	}
	if list[0].FirstSeen == 0 {
		t.Error("FirstSeen was not populated")
	}

	list[0].Attempts = 2
	if err := sm.AddPending(list[0]); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Pending()
	if len(got) != 1 || got[0].Attempts != 2 || got[0].CourseName != "Algo" {
		t.Fatalf("reloaded pending = %+v", got)
	}
	if err := reloaded.RemovePending("k1"); err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Pending()) != 0 {
		t.Error("pending entry was not removed")
	}
}

func TestStateManagerPrunesExpiredRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	recent := TodayDate(NowWIB()) + "_recent"
	old := "2000-01-01_old"

	sf := stateFile{
		AttendedKeys: []string{recent, old, "old", "raw-key"},
		LastUpdated:  "2000-01-01T00:00:00Z",
	}
	data, err := json.Marshal(sf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	sm, err := NewStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sm.Has(recent) {
		t.Errorf("recent record was pruned")
	}
	if !sm.Has("raw-key") {
		t.Errorf("raw session key was pruned")
	}
	if sm.Has(old) || sm.Has("old") {
		t.Errorf("expired record was not pruned")
	}
}

// NewStateManager is a non-exclusive state manager used only by tests.
func NewStateManager(path string) (*StateManager, error) {
	return newStateManager(path, false)
}

func TestStateManager(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "attended_keys.json")

	sm, err := NewStateManager(statePath)
	if err != nil {
		t.Fatalf("new state manager: %v", err)
	}

	if sm.Has("key1") {
		t.Fatal("expected key1 to be absent")
	}

	if err := sm.AddRecord(PresenceRecord{Key: "key1"}, PresenceRecord{Key: "key2"}); err != nil {
		t.Fatalf("add keys: %v", err)
	}

	if !sm.Has("key1") || !sm.Has("key2") {
		t.Fatal("expected key1 and key2 to be present")
	}
	if total, _, _ := sm.counts(""); total != 2 {
		t.Fatalf("expected count 2, got %d", total)
	}

	// Reload from disk
	sm2, err := NewStateManager(statePath)
	if err != nil {
		t.Fatalf("reload state manager: %v", err)
	}
	if !sm2.Has("key1") || !sm2.Has("key2") {
		t.Fatal("persisted keys not found after reload")
	}

	if err := sm2.AddRecord(PresenceRecord{Key: "2026-09-10_abc"}, PresenceRecord{Key: "2026-09-10_def"}, PresenceRecord{Key: "2026-09-09_xyz"}); err != nil {
		t.Fatalf("add prefixed keys: %v", err)
	}

	todayRecords := sm2.RecordsWithPrefix("2026-09-10_")
	if len(todayRecords) != 2 {
		t.Fatalf("expected 2 records with prefix, got %d", len(todayRecords))
	}
	if todayRecords[0].Key != "2026-09-10_abc" || todayRecords[1].Key != "2026-09-10_def" {
		t.Fatalf("unexpected records: %v", todayRecords)
	}
}

func TestStateManager_CreatesDirectory(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested", "sub", "attended_keys.json")

	sm, err := NewStateManager(nested)
	if err != nil {
		t.Fatalf("expected nested directory to be created: %v", err)
	}
	if err := sm.AddRecord(PresenceRecord{Key: "test-key"}); err != nil {
		t.Fatalf("failed to add key: %v", err)
	}
}

func TestExclusiveStateManagerRejectsSecondOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	first, err := NewExclusiveStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := NewExclusiveStateManager(path); err == nil {
		t.Fatal("expected second state owner to be rejected")
	}
}

func TestStateManager_Records(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "attended_keys.json")

	sm, err := NewStateManager(statePath)
	if err != nil {
		t.Fatalf("new state manager: %v", err)
	}

	rec := PresenceRecord{
		Key:        "2026-09-10_key1",
		CourseName: "Pemrograman Web",
		Dosen:      "Dr. Tech",
		Time:       "08:30",
	}

	if err := sm.AddRecord(rec); err != nil {
		t.Fatalf("add record: %v", err)
	}

	if !sm.Has("2026-09-10_key1") {
		t.Fatal("expected key to exist")
	}

	recs := sm.RecordsWithPrefix("2026-09-10_")
	if len(recs) != 1 {
		t.Fatalf("expected 1 record, got %d", len(recs))
	}
	if recs[0].CourseName != "Pemrograman Web" || recs[0].Dosen != "Dr. Tech" {
		t.Fatalf("unexpected record details: %+v", recs[0])
	}

	// Reload and verify persistence
	sm2, err := NewStateManager(statePath)
	if err != nil {
		t.Fatalf("reload state manager: %v", err)
	}
	recs2 := sm2.RecordsWithPrefix("2026-09-10_")
	if len(recs2) != 1 || recs2[0].CourseName != "Pemrograman Web" {
		t.Fatalf("unexpected reloaded records: %+v", recs2)
	}
}

func TestStateManager_LegacyMigration(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "legacy.json")

	// Write old-style JSON without records field
	oldJSON := `{"attended_keys":["legacy-key","2026-09-10_legacy"],"last_updated":"2026-09-10T00:00:00Z"}`
	if err := os.WriteFile(statePath, []byte(oldJSON), 0644); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}

	sm, err := NewStateManager(statePath)
	if err != nil {
		t.Fatalf("load legacy state: %v", err)
	}

	if !sm.Has("legacy-key") || !sm.Has("2026-09-10_legacy") {
		t.Fatal("expected legacy keys to exist")
	}

	recs := sm.RecordsWithPrefix("2026-09-10_")
	if len(recs) != 1 {
		t.Fatalf("expected 1 legacy record, got %d", len(recs))
	}
	if recs[0].Key != "2026-09-10_legacy" || recs[0].CourseName != "" {
		t.Fatalf("unexpected legacy record: %+v", recs[0])
	}
}

func TestStateManager_CountWithPrefix(t *testing.T) {
	sm := &StateManager{
		records: make(map[string]PresenceRecord),
	}
	sm.records["2026-09-11_a"] = PresenceRecord{Key: "2026-09-11_a"}
	sm.records["2026-09-11_b"] = PresenceRecord{Key: "2026-09-11_b"}
	sm.records["2026-09-10_c"] = PresenceRecord{Key: "2026-09-10_c"}

	if _, cnt, _ := sm.counts("2026-09-11_"); cnt != 2 {
		t.Fatalf("expected 2, got %d", cnt)
	}
	if _, cnt, _ := sm.counts("2026-09-12_"); cnt != 0 {
		t.Fatalf("expected 0, got %d", cnt)
	}
}

func BenchmarkStateManager_Counts(b *testing.B) {
	sm := &StateManager{
		records: make(map[string]PresenceRecord),
	}
	for i := 0; i < 100; i++ {
		k := "2026-09-11_" + string(rune('A'+i))
		sm.records[k] = PresenceRecord{Key: k}
	}
	for i := 0; i < 50; i++ {
		k := "2026-09-10_" + string(rune('A'+i))
		sm.records[k] = PresenceRecord{Key: k}
	}
	b.ResetTimer()
	for b.Loop() {
		_, _, _ = sm.counts("2026-09-11_")
	}
}

func BenchmarkStateManager_AddRecord_1k(b *testing.B) {
	benchmarkAddRecord(b, 1000)
}
func BenchmarkStateManager_AddRecord_10k(b *testing.B) { benchmarkAddRecord(b, 10000) }
func BenchmarkStateManager_AddRecord_50k(b *testing.B) { benchmarkAddRecord(b, 50000) }
func benchmarkAddRecord(b *testing.B, size int) {
	dir := b.TempDir()
	statePath := filepath.Join(dir, "bench.json")
	sm, err := NewStateManager(statePath)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < size; i++ {
		sm.records[fmt.Sprintf("key_%05d", i)] = PresenceRecord{
			Key:        fmt.Sprintf("key_%05d", i),
			CourseName: "Pemrograman Web Lanjut",
			Dosen:      "Dr. Dosen Pengampu, S.Kom., M.T.",
			Time:       "08:00",
		}
	}
	b.ResetTimer()
	for b.Loop() {
		if err := sm.AddRecord(PresenceRecord{
			Key:        "key_00000",
			CourseName: "Sistem Terdistribusi",
			Dosen:      "Dr. Lecturer",
			Time:       "10:00",
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStateManager_NewStateManager_10k(b *testing.B) {
	dir := b.TempDir()
	statePath := filepath.Join(dir, "bench_load_10k.json")
	sm, err := NewStateManager(statePath)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 10000; i++ {
		sm.records[fmt.Sprintf("key_%05d", i)] = PresenceRecord{
			Key:        fmt.Sprintf("key_%05d", i),
			CourseName: "Pemrograman Web Lanjut",
			Dosen:      "Dr. Dosen Pengampu, S.Kom., M.T.",
			Time:       "08:00",
		}
	}
	if err := sm.saveLocked(); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for b.Loop() {
		_, err := NewStateManager(statePath)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func TestStateRollbackAndUniqueCount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	sm, err := NewStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := PresenceRecord{Key: "id", CourseName: "prior"}
	if err := sm.AddRecord(raw, PresenceRecord{Key: TodayDate(NowWIB()) + "_id"}); err != nil {
		t.Fatal(err)
	}
	if total, _, _ := sm.counts(""); total != 1 {
		t.Fatalf("paired record counted %d times", total)
	}
	if err := sm.AddPending(PendingSubmission{Key: "pending"}); err != nil {
		t.Fatal(err)
	}
	sm.path = filepath.Join(t.TempDir(), "missing", "file")
	if sm.AddRecord(PresenceRecord{Key: "id"}, PresenceRecord{Key: "new"}) == nil || sm.Has("new") || sm.records["id"] != raw {
		t.Fatal("failed write changed attendance")
	}
	if sm.AddPending(PendingSubmission{Key: "new"}) == nil || sm.RemovePending("pending") == nil || len(sm.Pending()) != 1 || sm.Pending()[0].Key != "pending" {
		t.Fatal("failed write changed queue")
	}
}
func TestCorruptStateReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	for _, data := range []string{"{", "null", "", "{}"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewExclusiveStateManager(path); err == nil {
			t.Fatal("accepted invalid state")
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != data {
			t.Fatal("state overwritten")
		}
	}
	if err := os.WriteFile(path, []byte(`{"attended_keys":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	sm, err := NewExclusiveStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	sm.Close()
}

func BenchmarkStateManager_AddRecord_100k(b *testing.B) { benchmarkAddRecord(b, 100000) }

func TestDailyRetentionAndCountsRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	sm, err := NewStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = sm.AddRecord(PresenceRecord{Key: "old"}, PresenceRecord{Key: "2000-01-01_old"}); err != nil {
		t.Fatal(err)
	}
	if total, _, _ := sm.counts(""); total != 1 {
		t.Fatal(total)
	}
	sm.nextPrune = time.Time{}
	sm.path = t.TempDir()
	if err = sm.AddRecord(PresenceRecord{Key: "failed"}); err == nil || !sm.Has("old") || sm.Has("failed") {
		t.Fatal("rollback", err)
	}
	sm.path = path
	if err = sm.AddRecord(PresenceRecord{Key: "current"}, PresenceRecord{Key: "extra"}); err != nil {
		t.Fatal(err)
	}
	if total, _, _ := sm.counts(""); total != 2 {
		t.Fatal(total)
	}
	loaded, err := NewStateManager(path)
	if err != nil || !loaded.Has("current") || !loaded.Has("extra") || sm.Has("2000-01-01_old") || sm.Has("old") || loaded.Has("failed") {
		t.Fatal("incorrect snapshot", err)
	}
}

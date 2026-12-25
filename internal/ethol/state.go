package ethol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type PresenceRecord struct {
	Key        string `json:"key"`
	CourseName string `json:"course_name,omitempty"`
	Dosen      string `json:"dosen,omitempty"`
	Time       string `json:"time,omitempty"`
}

// PendingSubmission is a presence submission that failed and is retried later.
type PendingSubmission struct {
	Key         string `json:"key"`
	CourseNomor int    `json:"course_nomor"`
	JenisSchema int    `json:"jenis_schema"`
	KuliahAsal  int    `json:"kuliah_asal"`
	CourseName  string `json:"course_name,omitempty"`
	Dosen       string `json:"dosen,omitempty"`
	Attempts    int    `json:"attempts"`
	FirstSeen   int64  `json:"first_seen"`
}

type stateFile struct {
	AttendedKeys []string                  `json:"attended_keys"`
	Records      map[string]PresenceRecord `json:"records,omitempty"`
	Pending      []PendingSubmission       `json:"pending,omitempty"`
	LastUpdated  string                    `json:"last_updated"`
}

type StateManager struct {
	mu       sync.RWMutex
	path     string
	records  map[string]PresenceRecord
	pending  map[string]PendingSubmission
	keyList  []string
	lockFile *os.File
}

func NewExclusiveStateManager(path string) (*StateManager, error) {
	return newStateManager(path, true)
}

func newStateManager(path string, exclusive bool) (_ *StateManager, err error) {
	sm := &StateManager{
		path:    path,
		pending: make(map[string]PendingSubmission),
	}

	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("ensure state directory: %w", err)
		}
	}

	probeFile, err := os.CreateTemp(dir, ".state-probe-*")
	if err != nil {
		return nil, fmt.Errorf("state directory not writable: %w", err)
	}
	probeName := probeFile.Name()
	_ = probeFile.Close()
	_ = os.Remove(probeName)
	if exclusive {
		sm.lockFile, err = lockState(path + ".lock")
		if err != nil {
			return nil, fmt.Errorf("lock state file: %w", err)
		}
		defer func() {
			if err != nil {
				_ = sm.Close()
			}
		}()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			sm.records = make(map[string]PresenceRecord)
			return sm, nil
		}
		return nil, fmt.Errorf("read state file: %w", err)
	}

	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("empty state file")
	}

	var sf stateFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return nil, fmt.Errorf("parse state file: %w", err)
	}

	if sf.AttendedKeys == nil && sf.Records == nil && sf.Pending == nil && sf.LastUpdated == "" {
		return nil, fmt.Errorf("unrecognized state file")
	}
	sm.records = sf.Records
	if sm.records == nil {
		sm.records = make(map[string]PresenceRecord, len(sf.AttendedKeys))
	}

	for k, rec := range sf.Records {
		if k == "" || (rec.Key != "" && rec.Key != k) {
			return nil, fmt.Errorf("invalid state record key")
		}
		if rec.Key == "" {
			rec.Key = k
			sm.records[k] = rec
		}
	}
	for _, k := range sf.AttendedKeys {
		if k == "" {
			return nil, fmt.Errorf("empty attendance key")
		}
		if _, ok := sm.records[k]; !ok {
			sm.records[k] = PresenceRecord{Key: k}
		}
	}
	for _, p := range sf.Pending {
		if p.Key == "" || p.Attempts < 0 {
			return nil, fmt.Errorf("invalid pending submission")
		}
		sm.pending[p.Key] = p
	}

	sm.pruneExpiredLocked(NowWIB())
	return sm, nil
}

// stateRetentionDays bounds how long date-prefixed attendance records are kept.
const stateRetentionDays = 365

// pruneExpiredLocked drops date-prefixed keys (YYYY-MM-DD_...) older than the
// retention horizon. Undated legacy keys have no reliable expiry.
// ponytail: pruned only on load; add periodic pruning if a single run outlives
// the horizon.
func (sm *StateManager) pruneExpiredLocked(now time.Time) {
	cutoff := now.AddDate(0, 0, -stateRetentionDays).Format("2006-01-02")
	for k := range sm.records {
		if !isDatePrefixedKey(k) {
			continue
		}
		if k[:10] < cutoff {
			raw := k[11:]
			paired := sm.records[k]
			paired.Key = raw
			if rec, ok := sm.records[raw]; ok && rec == paired {
				delete(sm.records, raw)
			}
			delete(sm.records, k)
		}
	}
}

// isDatePrefixedKey reports whether k starts with a YYYY-MM-DD_ prefix. It avoids
// time.Parse so pruning stays allocation-free on large state files.
func isDatePrefixedKey(k string) bool {
	if len(k) < 11 || k[10] != '_' {
		return false
	}
	for i := 0; i < 10; i++ {
		if i == 4 || i == 7 {
			if k[i] != '-' {
				return false
			}
			continue
		}
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	return true
}

func (sm *StateManager) Close() error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if sm.lockFile == nil {
		return nil
	}
	err := sm.lockFile.Close()
	sm.lockFile = nil
	return err
}

func (sm *StateManager) Has(key string) bool {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	_, ok := sm.records[key]
	return ok
}

func (sm *StateManager) counts(prefix string) (total, today, pending int) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	total = len(sm.records)
	for k := range sm.records {
		if strings.HasPrefix(k, prefix) {
			today++
		}
		if isDatePrefixedKey(k) {
			if _, ok := sm.records[k[11:]]; ok {
				total--
			}
		}
	}
	return total, today, len(sm.pending)
}

// RecordsWithPrefix returns all presence records whose key starts with prefix, sorted by key.
func (sm *StateManager) RecordsWithPrefix(prefix string) []PresenceRecord {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	var matched []PresenceRecord
	for k, rec := range sm.records {
		if strings.HasPrefix(k, prefix) {
			matched = append(matched, rec)
		}
	}
	slices.SortFunc(matched, func(a, b PresenceRecord) int {
		return strings.Compare(a.Key, b.Key)
	})
	return matched
}

// AddRecord adds presence records with course metadata.
// ponytail: flat JSON state; upgrade to SQLite when state exceeds 10k items.
func (sm *StateManager) AddRecord(recs ...PresenceRecord) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	for _, rec := range recs {
		if rec.Key == "" {
			return fmt.Errorf("empty attendance key")
		}
	}
	previous := make(map[string]PresenceRecord, len(recs))
	for _, rec := range recs {
		if _, saved := previous[rec.Key]; !saved {
			previous[rec.Key] = sm.records[rec.Key]
		}
		sm.records[rec.Key] = rec
	}
	if err := sm.saveLocked(); err != nil {
		for key, old := range previous {
			if old.Key == "" {
				delete(sm.records, key)
			} else {
				sm.records[key] = old
			}
		}
		return err
	}
	return nil
}

// AddPending records or updates a failed submission for later retry.
func (sm *StateManager) AddPending(p PendingSubmission) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if p.Key == "" || p.Attempts < 0 {
		return fmt.Errorf("invalid pending submission")
	}
	existing, ok := sm.pending[p.Key]
	if ok {
		if p.Attempts == 0 {
			p.Attempts = existing.Attempts
		}
		p.FirstSeen = existing.FirstSeen
	}
	if p.FirstSeen == 0 {
		p.FirstSeen = time.Now().Unix()
	}
	sm.pending[p.Key] = p
	if err := sm.saveLocked(); err != nil {
		if ok {
			sm.pending[p.Key] = existing
		} else {
			delete(sm.pending, p.Key)
		}
		return err
	}
	return nil
}

// RemovePending drops a queued submission after success or permanent failure.
func (sm *StateManager) RemovePending(key string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	previous, ok := sm.pending[key]
	if !ok {
		return nil
	}
	delete(sm.pending, key)
	if err := sm.saveLocked(); err != nil {
		sm.pending[key] = previous
		return err
	}
	return nil
}

// Pending returns queued submissions sorted by first-seen time.
func (sm *StateManager) Pending() []PendingSubmission {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.sortedPendingLocked()
}

func (sm *StateManager) sortedPendingLocked() []PendingSubmission {
	if len(sm.pending) == 0 {
		return nil
	}
	list := make([]PendingSubmission, 0, len(sm.pending))
	for _, p := range sm.pending {
		list = append(list, p)
	}
	slices.SortFunc(list, func(a, b PendingSubmission) int {
		switch {
		case a.FirstSeen < b.FirstSeen:
			return -1
		case a.FirstSeen > b.FirstSeen:
			return 1
		default:
			return 0
		}
	})
	return list
}

func (sm *StateManager) saveLocked() error {
	sm.keyList = sm.keyList[:0]
	records := sm.records
	sm.keyList = slices.Grow(sm.keyList, len(records))
	for k := range records {
		sm.keyList = append(sm.keyList, k)
	}
	slices.Sort(sm.keyList)

	sf := stateFile{
		AttendedKeys: sm.keyList,
		Records:      records,
		Pending:      sm.sortedPendingLocked(),
		LastUpdated:  time.Now().Format(time.RFC3339),
	}

	return writeAtomic(sm.path, func(f *os.File) error { return json.NewEncoder(f).Encode(sf) })
}

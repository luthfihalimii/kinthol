package ethol

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	backup := path + ".backup"
	target := filepath.Join(dir, "new", "state.json")
	sm, err := NewExclusiveStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = sm.AddRecord(PresenceRecord{Key: "a"}); err != nil {
		t.Fatal(err)
	}
	if err = BackupState(path, backup); err == nil {
		t.Fatal("backed up active writer")
	}
	if err = sm.Close(); err != nil {
		t.Fatal(err)
	}
	for suffix, content := range map[string]string{".telegram-offset": "12\n", ".session": "secret", ".reminders.json": "{}"} {
		if err = os.WriteFile(path+suffix, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = BackupState(path, backup); err != nil {
		t.Fatal(err)
	}
	if BackupState(path, backup) == nil {
		t.Fatal("overwrote backup")
	}
	if err = RestoreState(target, backup); err != nil {
		t.Fatal(err)
	}
	if RestoreState(target, backup) == nil {
		t.Fatal("overwrote target")
	}
	if _, err = os.Stat(target + ".session"); !os.IsNotExist(err) {
		t.Fatal("copied session")
	}
	if b, e := os.ReadFile(target + ".telegram-offset"); e != nil || string(b) != "12\n" {
		t.Fatal(e)
	}
	restored, err := NewStateManager(target)
	if err != nil || !restored.Has("a") {
		t.Fatal(err)
	}
	if err = os.WriteFile(backup, []byte(`{"Files":{"":"e30="}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if RestoreState(filepath.Join(dir, "bad", "state"), backup) == nil {
		t.Fatal("accepted corrupt backup")
	}
}

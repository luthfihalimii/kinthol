package ethol

import (
	"path/filepath"
	"testing"
	"time"
)

func TestReminderSettingsDefaultsAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reminders.json")

	got, err := LoadReminderSettings(path)
	if err == nil {
		t.Error("expected an error for a missing settings file")
	}
	if got != DefaultReminderSettings() {
		t.Errorf("missing file should yield defaults, got %+v", got)
	}

	settings := DefaultReminderSettings()
	settings.DigestDay = int(time.Friday)
	settings.DigestHour = 9
	settings.ClassLeadMin = 30
	if err := settings.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := LoadReminderSettings(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.DigestDay != int(time.Friday) || loaded.DigestHour != 9 || loaded.ClassLeadMin != 30 {
		t.Errorf("round-trip mismatch: %+v", loaded)
	}
}

func TestReminderSettingsNormalized(t *testing.T) {
	s := ReminderSettings{DigestDay: 9, DigestHour: 42, ClassLeadMin: -1, TaskWindowHr: 0}
	got := s.normalized()
	if got.DigestDay != int(time.Monday) || got.DigestHour != 7 || got.ClassLeadMin != 15 || got.TaskWindowHr != 24 {
		t.Errorf("normalized = %+v", got)
	}
}

func TestReminderEngineUpdateSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reminders.json")
	re := NewReminderEngine(nil, nil, nil, nil)
	re.SetSettingsPath(path)

	if err := re.UpdateSettings(func(s *ReminderSettings) { s.ClassReminder = false }); err != nil {
		t.Fatalf("update: %v", err)
	}
	if re.Settings().ClassReminder {
		t.Error("expected ClassReminder to be disabled")
	}

	reloaded := NewReminderEngine(nil, nil, nil, nil)
	reloaded.SetSettingsPath(path)
	if reloaded.Settings().ClassReminder {
		t.Error("persisted setting was not reloaded")
	}
}

func TestReminderSettingsFailedWriteAndLimits(t *testing.T) {
	re := NewReminderEngine(nil, nil, nil, nil)
	re.SetSettingsPath(filepath.Join(t.TempDir(), "absent", "settings"))
	if err := re.UpdateSettings(func(s *ReminderSettings) { s.Enabled = false }); err == nil || !re.Settings().Enabled {
		t.Fatal("settings changed after failed save")
	}
	s := ReminderSettings{ClassLeadMin: 721, TaskWindowHr: 337}
	if n := s.normalized(); n.ClassLeadMin != 15 || n.TaskWindowHr != 24 {
		t.Fatal(n)
	}
}

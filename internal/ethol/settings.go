package ethol

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// ReminderSettings controls proactive reminders and the weekly digest.
type ReminderSettings struct {
	Stages        bool `json:"stages"`
	Updates       bool `json:"updates"`
	Minimum       int  `json:"minimum"`
	Enabled       bool `json:"enabled"`
	ClassReminder bool `json:"class_reminder"`
	TaskReminder  bool `json:"task_reminder"`
	Daily         bool `json:"daily"`
	Digest        bool `json:"digest"`
	DigestDay     int  `json:"digest_day"`
	DigestHour    int  `json:"digest_hour"`
	ClassLeadMin  int  `json:"class_lead_min"`
	TaskWindowHr  int  `json:"task_window_hr"`
}

func DefaultReminderSettings() ReminderSettings {
	return ReminderSettings{
		Enabled:       true,
		ClassReminder: true,
		TaskReminder:  true,
		Digest:        true,
		DigestDay:     int(time.Monday),
		DigestHour:    7,
		ClassLeadMin:  15,
		TaskWindowHr:  24,
	}
}

// LoadReminderSettings reads settings from path, falling back to defaults when
// the file is missing and repairing out-of-range values.
func LoadReminderSettings(path string) (ReminderSettings, error) {
	defaults := DefaultReminderSettings()
	if path == "" {
		return defaults, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return defaults, err
	}
	settings := defaults
	if err := json.Unmarshal(data, &settings); err != nil {
		return defaults, fmt.Errorf("parse reminder settings: %w", err)
	}
	return settings.normalized(), nil
}

func (s ReminderSettings) Save(path string) error {
	if path == "" {
		return nil
	}
	data, err := json.Marshal(s.normalized())
	if err != nil {
		return fmt.Errorf("marshal reminder settings: %w", err)
	}
	return writeFileAtomic(path, data)
}

func (s ReminderSettings) normalized() ReminderSettings {
	if s.Minimum < 0 || s.Minimum > 100 {
		s.Minimum = 0
	}
	if s.DigestDay < 0 || s.DigestDay > 6 {
		s.DigestDay = int(time.Monday)
	}
	if s.DigestHour < 0 || s.DigestHour > 23 {
		s.DigestHour = 7
	}
	if s.ClassLeadMin <= 0 || s.ClassLeadMin > 720 {
		s.ClassLeadMin = 15
	}
	if s.TaskWindowHr <= 0 || s.TaskWindowHr > 336 {
		s.TaskWindowHr = 24
	}
	return s
}

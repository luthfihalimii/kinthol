package ethol

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

var backupSuffixes = []string{"", ".notifications.json", ".reminders.json", ".reminders.json.sent", ".reminders.json.watch", ".telegram-offset"}

type snapshot struct {
	Files  map[string][]byte
	SHA256 [32]byte
}

// BackupState excludes login cookies and credentials. Stop all writers first.
func BackupState(path, target string) error {
	lock, err := lockState(path + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	files := make(map[string][]byte)
	for _, suffix := range backupSuffixes {
		info, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("not a regular state file: %s", suffix)
		}
		data, err := os.ReadFile(path + suffix)
		if err != nil {
			return err
		}
		if suffix == ".telegram-offset" {
			if _, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 63); err != nil {
				return errors.New("invalid Telegram offset")
			}
		} else if !json.Valid(data) {
			return fmt.Errorf("invalid state JSON: %s", suffix)
		}
		files[suffix] = data
	}
	if len(files) == 0 {
		return errors.New("no state files found")
	}
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(snapshot{files, sha256.Sum256(data)}); err != nil {
		return err
	}
	return f.Sync()
}

// RestoreState requires a new directory so a restore cannot mix two accounts.
func RestoreState(path, source string) error {
	raw, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	var snap snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	data, err := json.Marshal(snap.Files)
	if err != nil || len(snap.Files) == 0 || sha256.Sum256(data) != snap.SHA256 {
		return errors.New("invalid backup checksum")
	}
	for suffix := range snap.Files {
		if !slices.Contains(backupSuffixes, suffix) {
			return errors.New("unknown state file")
		}
	}
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("restore requires a new state directory: %w", err)
	}
	for suffix, b := range snap.Files {
		if err := writeFileAtomic(path+suffix, b); err != nil {
			return err
		}
	}
	if _, ok := snap.Files[""]; ok {
		_, err = newStateManager(path, false)
	}
	return err
}

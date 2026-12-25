package ethol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type NotificationItem struct {
	IDNotifikasi   string `json:"idNotifikasi"`
	KodeNotifikasi string `json:"kodeNotifikasi"`
	Keterangan     string `json:"keterangan"`
	Status         any    `json:"status"`
}

func (n *NotificationItem) UnmarshalJSON(data []byte) error {
	// ponytail: coercing string|int|float ID; upgrade if API introduces nested ID structures.
	type Alias NotificationItem
	aux := &struct {
		IDNotifikasi any `json:"idNotifikasi"`
		*Alias
	}{
		Alias: (*Alias)(n),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	switch val := aux.IDNotifikasi.(type) {
	case string:
		n.IDNotifikasi = strings.TrimSpace(val)
	case float64:
		n.IDNotifikasi = strconv.FormatInt(int64(val), 10)
	case int:
		n.IDNotifikasi = strconv.Itoa(val)
	default:
		n.IDNotifikasi = ""
	}
	return nil
}

func (am *AcademicManager) addProcessedNotifLocked(id string) {
	if am.processedNotifIDs == nil {
		am.processedNotifIDs = make(map[string]struct{})
	}
	if _, exists := am.processedNotifIDs[id]; exists {
		return
	}
	if len(am.processedNotifQueue) < maxNotifHistory {
		am.processedNotifQueue = append(am.processedNotifQueue, id)
	} else {
		oldest := am.processedNotifQueue[am.notifHead]
		delete(am.processedNotifIDs, oldest)
		am.processedNotifQueue[am.notifHead] = id
		am.notifHead = (am.notifHead + 1) % maxNotifHistory
	}
	am.processedNotifIDs[id] = struct{}{}
}

func (am *AcademicManager) fetchUnreadNotifications(ctx context.Context) ([]NotificationItem, error) {
	checkURL := fmt.Sprintf("%s/api/notifikasi/mahasiswa-belum-baca", am.baseURL)
	reqCheck, err := http.NewRequestWithContext(ctx, http.MethodGet, checkURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create check unread req: %w", err)
	}

	respCheck, err := am.client.Do(reqCheck)
	if err != nil {
		return nil, fmt.Errorf("fetch unread count: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(respCheck.Body, 4096))
		_ = respCheck.Body.Close()
	}()

	if respCheck.StatusCode == http.StatusUnauthorized || respCheck.StatusCode == http.StatusForbidden {
		return nil, ErrUnauthorized
	}
	if respCheck.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("check unread count failed: HTTP %d", respCheck.StatusCode)
	}

	var countData struct {
		Jumlah any `json:"jumlah"`
	}
	if err := json.NewDecoder(io.LimitReader(respCheck.Body, 64*1024)).Decode(&countData); err != nil {
		return nil, fmt.Errorf("decode unread count: %w", err)
	}

	count, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(countData.Jumlah)))
	if err != nil || count < 0 {
		return nil, errors.New("invalid unread count")
	}
	if count == 0 {
		return nil, nil
	}

	notifURL := fmt.Sprintf("%s/api/notifikasi/mahasiswa?filterNotif=SEMUA", am.baseURL)
	return fetchList[NotificationItem](ctx, am.client, notifURL, "notifications")
}

type notificationHistory struct {
	IDs         []string
	PendingRead map[string]bool
}

func (am *AcademicManager) LoadNotificationHistory(path string) error {
	am.notifMu.Lock()
	defer am.notifMu.Unlock()
	am.mu.Lock()
	defer am.mu.Unlock()
	am.notifPath = path
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var history notificationHistory
	if err := json.Unmarshal(data, &history); err != nil {
		return err
	}
	for _, id := range history.IDs {
		am.addProcessedNotifLocked(id)
	}
	am.pendingRead = history.PendingRead
	am.pendingReads.Store(int64(len(am.pendingRead)))
	am.notifBaselineDone = true
	return nil
}

func (am *AcademicManager) saveNotificationHistory() error {
	if am.notifPath == "" {
		return nil
	}
	ids := am.processedNotifQueue
	if am.notifHead != 0 {
		ids = append(append([]string{}, ids[am.notifHead:]...), ids[:am.notifHead]...)
	}
	data, err := json.Marshal(notificationHistory{ids, am.pendingRead})
	if err != nil {
		return err
	}
	return writeFileAtomic(am.notifPath, data)
}

func (am *AcademicManager) InitNotificationBaseline(ctx context.Context) error {
	am.notifMu.Lock()
	defer am.notifMu.Unlock()
	items, err := am.fetchUnreadNotifications(ctx)
	if err != nil {
		return err
	}

	am.mu.Lock()
	defer am.mu.Unlock()

	for _, item := range items {
		if strings.TrimSpace(item.IDNotifikasi) == "" {
			continue
		}
		if item.Status != nil && parseCount(item.Status) != 1 {
			continue
		}
		am.addProcessedNotifLocked(item.IDNotifikasi)
	}
	if err := am.saveNotificationHistory(); err != nil {
		return err
	}
	am.notifBaselineDone = true
	return nil
}

func (am *AcademicManager) PollNotifications(
	ctx context.Context,
	onPresenceNotif func(context.Context, string) error,
	onTaskNotif func(context.Context, string) error,
	onOtherNotif func(context.Context, string, string) error,
) error {
	am.notifMu.Lock()
	defer am.notifMu.Unlock()
	if am.pendingRead == nil {
		am.pendingRead = make(map[string]bool)
	}
	items, err := am.fetchUnreadNotifications(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, item := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		id := item.IDNotifikasi
		if id == "" || (item.Status != nil && parseCount(item.Status) != 1) {
			continue
		}
		am.mu.RLock()
		_, seen := am.processedNotifIDs[id]
		am.mu.RUnlock()
		if seen || am.pendingRead[id] {
			continue
		}
		kode := strings.ToUpper(strings.TrimSpace(item.KodeNotifikasi))
		var sendErr error
		switch {
		case strings.Contains(kode, "PRESENSI"):
			if onPresenceNotif != nil {
				sendErr = onPresenceNotif(ctx, item.Keterangan)
			}
		case strings.Contains(kode, "TUGAS"):
			if onTaskNotif == nil {
				continue
			}
			sendErr = onTaskNotif(ctx, item.Keterangan)
		default:
			if onOtherNotif == nil {
				continue
			}
			sendErr = onOtherNotif(ctx, item.KodeNotifikasi, item.Keterangan)
		}
		if sendErr != nil {
			failures = append(failures, sendErr)
			continue
		}
		am.mu.Lock()
		am.addProcessedNotifLocked(id)
		am.mu.Unlock()
		am.pendingRead[id] = true
		am.pendingReads.Store(int64(len(am.pendingRead)))
		if err := am.saveNotificationHistory(); err != nil {
			return err
		}
	}
	if len(am.pendingRead) > 0 {
		for id := range am.pendingRead {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := am.markNotificationRead(ctx, id); err != nil {
				failures = append(failures, err)
				continue
			}
			delete(am.pendingRead, id)
			am.pendingReads.Store(int64(len(am.pendingRead)))
		}
		if err := am.saveNotificationHistory(); err != nil {
			return err
		}
	}
	return errors.Join(failures...)
}

func (am *AcademicManager) markNotificationRead(ctx context.Context, id string) error {
	readURL := fmt.Sprintf("%s/api/notifikasi/mahasiswa-baca-notif", am.baseURL)
	payload, err := json.Marshal(map[string]string{"idNotifikasi": id})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, readURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := am.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return unauthorizedStatus(resp.StatusCode, "mark notification read: HTTP %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (am *AcademicManager) StartNotificationPoller(
	ctx context.Context,
	interval time.Duration,
	ensureAuth func(ctx context.Context) error,
	onPresenceNotif func(context.Context, string) error,
	onTaskNotif func(context.Context, string) error,
	onOtherNotif func(context.Context, string, string) error,
) {
	if interval <= 0 {
		interval = 30 * time.Second
	}

	failures := 0
	alerted := false
	poll := func() {
		pollCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()

		am.mu.RLock()
		baselineDone := am.notifBaselineDone
		am.mu.RUnlock()

		run := func() error {
			if !baselineDone {
				return am.InitNotificationBaseline(pollCtx)
			}
			return am.PollNotifications(pollCtx, onPresenceNotif, onTaskNotif, onOtherNotif)
		}
		err := run()
		if errors.Is(err, ErrUnauthorized) && ensureAuth != nil {
			if err = ensureAuth(pollCtx); err == nil {
				err = run()
			}
		}
		if err == nil {
			failures = 0
			am.lastPoll.Store(time.Now().Unix())
		} else if !errors.Is(err, context.Canceled) {
			failures++
			slog.Warn("Notification poller cycle failed", "error", err)
		}
		if am.OnPollHealth != nil && ctx.Err() == nil && ((!alerted && failures >= 3) || (alerted && err == nil)) {
			message := "⚠️ Pemeriksaan notifikasi ETHOL gagal berulang kali. Notifikasi mungkin terlambat."
			if alerted {
				message = "✅ Pemeriksaan notifikasi ETHOL pulih."
			}
			if sendErr := am.OnPollHealth(ctx, message); sendErr == nil {
				alerted = !alerted
			} else {
				slog.Warn("Poll health alert failed", "error", sendErr)
			}
		}
	}

	poll()

	for {
		delay := interval
		if failures >= 3 {
			delay = max(interval, time.Minute)
		}
		timer := time.NewTimer(calculatePollerInterval(delay))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			poll()
		}
	}
}

func calculatePollerInterval(base time.Duration) time.Duration {
	return calculateJitter(base, 0.20)
}

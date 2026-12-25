package ethol

import (
	"fmt"
	"html"
	"strconv"
	"strings"
)

var reminderDayNames = [7]string{"Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"}

func boolTag(b bool) string {
	if b {
		return "✅ on"
	}
	return "❌ off"
}

func (s *Scanner) handleReminderCommand(args string) string {
	if s.reminders == nil {
		return "❌ <b>Reminder tidak tersedia.</b>"
	}

	parts := strings.Fields(args)
	key := "status"
	value := ""
	if len(parts) > 0 {
		key = strings.ToLower(parts[0])
	}
	if len(parts) > 1 {
		value = strings.ToLower(parts[1])
	}

	display := func() string {
		set := s.reminders.Settings()
		day := "Valid"
		if set.DigestDay >= 0 && set.DigestDay < len(reminderDayNames) {
			day = reminderDayNames[set.DigestDay]
		}
		minimum := "off"
		if set.Minimum > 0 {
			minimum = fmt.Sprintf("%d%%", set.Minimum)
		}
		return fmt.Sprintf(
			"🔔 <b>PENGATURAN REMINDER</b>\n\n"+
				"• Aktif: %s\n"+
				"• Reminder Kelas: %s\n"+
				"• Reminder Tugas: %s\n"+
				"• Bertingkat (7 hari, 3 hari, 1 hari, 1 jam): %s\n• Pantau jadwal, materi, pengumuman: %s\n• Batas kehadiran: %s (/settings minimum 0–100)\n"+
				"• Agenda harian: %s\n"+
				"• Digest Mingguan: %s (%s %02d:00 WIB)\n"+
				"• Lead Kelas: %d menit\n"+
				"• Jendela Tugas: %d jam\n\n"+
				"<i>Kelola: /reminder on|off|class on|off|task on|off|daily on|off|digest on|off|lead &lt;menit&gt;|window &lt;jam&gt;|day &lt;1-7|nama&gt;|hour &lt;0-23&gt;</i>",
			boolTag(set.Enabled), boolTag(set.ClassReminder), boolTag(set.TaskReminder),
			boolTag(set.Stages), boolTag(set.Updates), minimum, boolTag(set.Daily), boolTag(set.Digest), day, set.DigestHour, set.ClassLeadMin, set.TaskWindowHr)
	}

	switch key {
	case "", "status", "show":
		return display()
	case "on", "off":
		return s.applyReminder(func(set *ReminderSettings) { set.Enabled = key == "on" }, display)
	case "class":
		return s.toggleReminderFlag(value, func(set *ReminderSettings, b bool) { set.ClassReminder = b }, display)
	case "task":
		return s.toggleReminderFlag(value, func(set *ReminderSettings, b bool) { set.TaskReminder = b }, display)
	case "stages":
		return s.toggleReminderFlag(value, func(set *ReminderSettings, b bool) { set.Stages = b }, display)
	case "updates":
		return s.toggleReminderFlag(value, func(set *ReminderSettings, b bool) { set.Updates = b }, display)
	case "minimum":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 100 {
			return "⚠️ Gunakan /settings minimum 0–100. Nilai 0 menonaktifkan peringatan."
		}
		return s.applyReminder(func(set *ReminderSettings) { set.Minimum = n }, display)
	case "daily":
		return s.toggleReminderFlag(value, func(set *ReminderSettings, b bool) { set.Daily = b }, display)
	case "digest":
		return s.toggleReminderFlag(value, func(set *ReminderSettings, b bool) { set.Digest = b }, display)
	case "lead":
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 || n > 720 {
			return "⚠️ Nilai lead kelas harus 1-720 menit. Contoh: <code>/reminder lead 20</code>"
		}
		return s.applyReminder(func(set *ReminderSettings) { set.ClassLeadMin = n }, display)
	case "window":
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 || n > 336 {
			return "⚠️ Jendela tugas harus 1-336 jam. Contoh: <code>/reminder window 48</code>"
		}
		return s.applyReminder(func(set *ReminderSettings) { set.TaskWindowHr = n }, display)
	case "day":
		n, err := parseReminderDay(value)
		if err != nil {
			return "⚠️ Hari digest tidak valid. Contoh: <code>/reminder day senin</code>"
		}
		return s.applyReminder(func(set *ReminderSettings) { set.DigestDay = n }, display)
	case "hour":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 23 {
			return "⚠️ Jam digest harus 0-23. Contoh: <code>/reminder hour 7</code>"
		}
		return s.applyReminder(func(set *ReminderSettings) { set.DigestHour = n }, display)
	default:
		return "❓ Sub-perintah tidak dikenal. Ketik /reminder untuk melihat pengaturan."
	}

}

func (s *Scanner) applyReminder(mut func(*ReminderSettings), display func() string) string {
	if err := s.reminders.UpdateSettings(mut); err != nil {
		return fmt.Sprintf("❌ <b>Gagal Menyimpan Pengaturan:</b> %s", html.EscapeString(errorText(err)))
	}
	return display()
}

func (s *Scanner) toggleReminderFlag(value string, set func(*ReminderSettings, bool), display func() string) string {
	switch value {
	case "on", "1", "true", "ya":
		return s.applyReminder(func(s *ReminderSettings) { set(s, true) }, display)
	case "off", "0", "false", "tidak":
		return s.applyReminder(func(s *ReminderSettings) { set(s, false) }, display)
	default:
		return "❓ Gunakan on/off. Contoh: <code>/reminder class off</code>"
	}
}

func parseReminderDay(value string) (int, error) {
	if n, err := strconv.Atoi(value); err == nil {
		if n >= 0 && n <= 6 {
			return n, nil
		}
		if n == 7 {
			return 0, nil
		}
		return 0, fmt.Errorf("day out of range")
	}
	for i, name := range reminderDayNames {
		if strings.HasPrefix(strings.ToLower(name), value) && value != "" {
			return i, nil
		}
	}
	return 0, fmt.Errorf("unknown day")
}

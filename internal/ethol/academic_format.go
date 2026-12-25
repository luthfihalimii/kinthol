package ethol

import (
	"fmt"
	"html"
	"strings"
	"time"
)

func formatTasksText(tasks []TaskItem) string {
	if len(tasks) == 0 {
		return "📝 <b>DAFTAR TUGAS BELUM SELESAI</b>\n\nTidak ada tugas aktif atau semua tugas sudah dikumpulkan! 🎉"
	}

	var sb strings.Builder
	sb.Grow(len(tasks) * 128)
	sb.WriteString(fmt.Sprintf("📝 <b>DAFTAR TUGAS BELUM SELESAI (%d)</b>\n\n", len(tasks)))

	now := NowWIB()
	for i, task := range tasks {
		badge := ""
		if dt, ok := parseTaskDeadline(task.Deadline); ok {
			if now.After(dt) {
				badge = "⚠️ [LEWAT] "
			} else if dt.Sub(now) <= 24*time.Hour {
				badge = "🚨 [SEGERA] "
			}
		}

		title := html.EscapeString(task.Title)

		matkul := html.EscapeString(task.CourseName)
		deadline := task.Deadline
		if deadline == "" {
			deadline = "-"
		}
		deadline = html.EscapeString(deadline)

		sb.WriteString(fmt.Sprintf("%d. %s<b>%s</b>\n", i+1, badge, title))
		if matkul != "" {
			sb.WriteString(fmt.Sprintf("   📚 %s\n", matkul))
		}
		sb.WriteString(fmt.Sprintf("   ⏰ Deadline: %s\n", deadline))
		if task.KuliahID > 0 {
			sb.WriteString(fmt.Sprintf("   🔗 https://ethol.pens.ac.id/mahasiswa/matakuliah/%d/tugas\n", task.KuliahID))
		}
		if i < len(tasks)-1 {
			sb.WriteString("\n")
		}
	}

	return strings.TrimSpace(sb.String())
}

func formatMaterialsText(materials []MaterialItem, videos []VideoItem, courses []Course) string {
	if len(materials) == 0 && len(videos) == 0 {
		return "📚 <b>MATERI & VIDEO KULIAH</b>\n\nBelum ada materi atau video perkuliahan yang diunggah."
	}

	var sb strings.Builder
	sb.Grow((len(materials) + len(videos)) * 128)
	sb.WriteString(fmt.Sprintf("📚 <b>MATERI & VIDEO KULIAH (%d materi, %d video)</b>\n\n", len(materials), len(videos)))

	courseMatMap := make(map[int][]MaterialItem)
	for _, m := range materials {
		courseMatMap[m.KuliahID] = append(courseMatMap[m.KuliahID], m)
	}
	courseVidMap := make(map[int][]VideoItem)
	for _, v := range videos {
		courseVidMap[v.KuliahID] = append(courseVidMap[v.KuliahID], v)
	}

	hasContent := false
	for _, c := range courses {
		cMats := courseMatMap[c.Nomor]
		cVids := courseVidMap[c.Nomor]
		if len(cMats) == 0 && len(cVids) == 0 {
			continue
		}
		hasContent = true

		sb.WriteString(fmt.Sprintf("📖 <b>%s</b>\n", html.EscapeString(c.CourseName())))
		for _, m := range cMats {
			tag := "📄 File"
			if m.Tipe == 2 {
				tag = "🔗 Link"
			}
			tgl := m.CreatedIndonesia
			if tgl == "" {
				tgl = "-"
			}
			title := m.ItemTitle()
			if title == "" {
				title = "Materi Kuliah"
			}
			sb.WriteString(fmt.Sprintf("• [%s] <b>%s</b> (%s)\n", tag, html.EscapeString(title), html.EscapeString(tgl)))
		}
		for _, v := range cVids {
			tgl := v.CreatedIndonesia
			if tgl == "" {
				tgl = "-"
			}
			title := v.ItemTitle()
			if title == "" {
				title = "Video Kuliah"
			}
			sb.WriteString(fmt.Sprintf("• [🎥 Video] <b>%s</b> (%s)\n", html.EscapeString(title), html.EscapeString(tgl)))
		}
		sb.WriteString(fmt.Sprintf("   🔗 https://ethol.pens.ac.id/mahasiswa/matakuliah/%d/materi\n\n", c.Nomor))
	}

	if !hasContent {
		return "📚 <b>MATERI & VIDEO KULIAH</b>\n\nBelum ada materi atau video perkuliahan yang diunggah."
	}

	return strings.TrimSpace(sb.String())
}

func formatScheduleText(items []ScheduleItem, now time.Time) string {
	if len(items) == 0 {
		return "📅 <b>JADWAL PERKULIAHAN</b>\n\nTidak ada jadwal perkuliahan yang ditemukan."
	}

	nowWIB := now.In(WIBLocation)
	todayVal := int(nowWIB.Weekday())
	if todayVal == 0 {
		todayVal = 7
	}

	var sb strings.Builder
	sb.Grow(len(items) * 128)
	sb.WriteString("📅 <b>JADWAL PERKULIAHAN</b>\n")

	currentDayVal := -1
	for _, item := range items {
		dayVal := item.DayValue()
		if dayVal != currentDayVal {
			currentDayVal = dayVal
			dayName := strings.ToUpper(strings.TrimSpace(item.Hari))
			if dayName == "" {
				dayName = "LAINNYA"
			}
			dayName = html.EscapeString(dayName)
			if dayVal == todayVal {
				sb.WriteString(fmt.Sprintf("\n📌 <b>%s (HARI INI)</b>\n", dayName))
			} else {
				sb.WriteString(fmt.Sprintf("\n📌 <b>%s</b>\n", dayName))
			}
		}

		mk := html.EscapeString(item.CourseName())
		jamAwal := html.EscapeString(item.JamAwal)
		jamAkhir := html.EscapeString(item.JamAkhir)
		ruang := html.EscapeString(item.Ruang)
		dosen := html.EscapeString(item.Dosen)

		sb.WriteString(fmt.Sprintf("• <b>%s</b>\n  🕒 %s - %s", mk, jamAwal, jamAkhir))
		if ruang != "" {
			sb.WriteString(fmt.Sprintf(" | 📍 %s", ruang))
		}
		if dosen != "" {
			sb.WriteString(fmt.Sprintf(" | 👨‍🏫 %s", dosen))
		}
		sb.WriteString("\n")
	}

	return strings.TrimSpace(sb.String())
}

func formatAnnouncementsText(items []AnnouncementItem) string {
	if len(items) == 0 {
		return "📢 <b>PENGUMUMAN KAMPUS</b>\n\nTidak ada pengumuman aktif saat ini."
	}

	// ponytail: display up to 5 most recent announcements with expandable blockquotes (capped at 750 runes) to avoid Telegram length overflow.
	limit := len(items)
	if limit > 5 {
		limit = 5
	}

	var sb strings.Builder
	sb.Grow(limit * 512)
	sb.WriteString(fmt.Sprintf("📢 <b>PENGUMUMAN KAMPUS (%d)</b>\n\n", len(items)))

	for i := 0; i < limit; i++ {
		item := items[i]
		var badges []string
		if item.IsPinned == 1 {
			badges = append(badges, "📌 [PINNED]")
		}
		if item.IsImportant == 1 {
			badges = append(badges, "🚨 [PENTING]")
		}
		badgeStr := ""
		if len(badges) > 0 {
			badgeStr = strings.Join(badges, " ") + " "
		}

		judul := html.EscapeString(item.Judul)
		tgl := html.EscapeString(item.ItemTime())
		if tgl == "" {
			tgl = "-"
		}

		cleanIsi := stripHTMLTags(item.ItemContent())
		runes := []rune(cleanIsi)
		if len(runes) > 750 {
			cleanIsi = string(runes[:750]) + "..."
		}
		cleanIsi = html.EscapeString(cleanIsi)

		sb.WriteString(fmt.Sprintf("• %s<b>%s</b>\n  📅 %s\n", badgeStr, judul, tgl))
		if cleanIsi != "" {
			sb.WriteString(fmt.Sprintf("  <blockquote expandable>%s</blockquote>\n", cleanIsi))
		}
		if i < limit-1 {
			sb.WriteString("\n")
		}
	}

	if len(items) > limit {
		sb.WriteString(fmt.Sprintf("\n<i>... dan %d pengumuman lainnya di ETHOL.</i>", len(items)-limit))
	}

	return strings.TrimSpace(sb.String())
}

func formatAttendanceText(courses []Course, stats *AttendanceStats) string {
	if len(courses) == 0 {
		return "📊 <b>REKAP PRESENSI KULIAH</b>\n\nTidak ada mata kuliah yang terdaftar."
	}

	var sb strings.Builder
	sb.WriteString("📊 <b>REKAP PRESENSI KULIAH</b>\n\n")
	sb.WriteString(fmt.Sprintf("📈 <b>Kehadiran Semester:</b> %.1f%%\n", stats.Percentage))
	sb.WriteString(fmt.Sprintf("📚 <b>Total Kehadiran:</b> %d / %d Sesi\n", stats.TotalMhsSemester, stats.TotalDosenSemester))
	sb.WriteString(fmt.Sprintf("📅 <b>Status Hari Ini:</b> %d / %d Kelas Hadir\n\n", stats.TotalMhsToday, stats.TotalDosenToday))
	sb.WriteString("<b>Rincian Mata Kuliah:</b>\n")

	for _, c := range stats.Breakdown {
		statusTag := "⚪ Belum Ada Sesi"
		if c.DToday > 0 {
			if c.MToday > 0 {
				statusTag = "🟢 Tervalidasi Hadir"
			} else {
				statusTag = "⚠️ Belum Hadir"
			}
		} else if c.MToday > 0 {
			statusTag = "🟢 Tervalidasi Hadir"
		}

		coursePct := 100.0
		if c.Total > 0 {
			coursePct = (float64(c.Hadir) / float64(c.Total)) * 100.0
		}

		sb.WriteString(fmt.Sprintf("• <b>%s</b>\n", html.EscapeString(c.Nama)))
		sb.WriteString(fmt.Sprintf("  Kehadiran: %d/%d (%.1f%%)\n", c.Hadir, c.Total, coursePct))
		sb.WriteString(fmt.Sprintf("  Status Hari Ini: %s\n", statusTag))
	}

	return strings.TrimSpace(sb.String())
}

func formatExamsText(utsItems []ExamItem, uasItems []ExamItem) string {
	if len(utsItems) == 0 && len(uasItems) == 0 {
		return "📝 <b>JADWAL UJIAN ONLINE</b>\n\nBelum ada jadwal UTS maupun UAS untuk semester aktif."
	}

	var sb strings.Builder
	sb.WriteString("📝 <b>JADWAL UJIAN ONLINE</b>\n")

	appendExamSection := func(title string, items []ExamItem) {
		if len(items) == 0 {
			return
		}
		sb.WriteString(fmt.Sprintf("\n📌 <b>%s</b>\n", title))
		for _, it := range items {
			mk := html.EscapeString(it.CourseName())
			if mk == "" {
				mk = "Mata Kuliah"
			}
			mulai := it.Ujian.MulaiIndonesia
			if mulai == "" {
				mulai = it.Ujian.Mulai
			}
			selesai := it.Ujian.SelesaiIndonesia
			if selesai == "" {
				selesai = it.Ujian.Selesai
			}
			waktuStr := "-"
			if mulai != "" || selesai != "" {
				waktuStr = fmt.Sprintf("%s – %s", html.EscapeString(mulai), html.EscapeString(selesai))
			}

			sb.WriteString(fmt.Sprintf("• <b>%s</b>\n  🕒 %s", mk, waktuStr))
			if it.Ruang != "" {
				sb.WriteString(fmt.Sprintf(" | 📍 %s", html.EscapeString(it.Ruang)))
			}
			if dosen := it.LecturerName(); dosen != "" {
				sb.WriteString(fmt.Sprintf(" | 👨‍🏫 %s", html.EscapeString(dosen)))
			}
			sb.WriteString("\n")
		}
	}

	appendExamSection("UJIAN TENGAH SEMESTER (UTS)", utsItems)
	appendExamSection("UJIAN AKHIR SEMESTER (UAS)", uasItems)

	return strings.TrimSpace(sb.String())
}

package ethol

import (
	"context"
	"fmt"
	"html"
	"strings"
)

type AnnouncementItem struct {
	ID               int    `json:"id"`
	Judul            string `json:"judul"`
	Isi              string `json:"isi"`
	IsiPengumuman    string `json:"isi_pengumuman"`
	WaktuIndonesia   string `json:"waktu_indonesia"`
	TanggalIndonesia string `json:"tanggal_indonesia"`
	IsImportant      int    `json:"is_important"`
	IsPinned         int    `json:"is_pinned"`
}

func (a AnnouncementItem) ItemTime() string {
	if a.WaktuIndonesia != "" {
		return a.WaktuIndonesia
	}
	return a.TanggalIndonesia
}

func (a AnnouncementItem) ItemContent() string {
	if a.Isi != "" {
		return a.Isi
	}
	return a.IsiPengumuman
}

func (am *AcademicManager) GetAnnouncements(ctx context.Context) ([]AnnouncementItem, error) {
	endpoint := fmt.Sprintf("%s/api/pengumuman-admin", am.baseURL)
	return cachedList(ctx, am, am.announcementCache, 0, endpoint, "announcements", func(a, b AnnouncementItem) int {
		if a.IsPinned != b.IsPinned {
			return b.IsPinned - a.IsPinned
		}
		if a.IsImportant != b.IsImportant {
			return b.IsImportant - a.IsImportant
		}
		return b.ID - a.ID
	})
}

func (am *AcademicManager) FormatAnnouncementsText(ctx context.Context) (string, error) {
	items, err := am.GetAnnouncements(ctx)
	if err != nil {
		return "", err
	}

	return formatAnnouncementsText(items), nil
}

func stripHTMLTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
			b.WriteByte(' ')
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	unescaped := html.UnescapeString(b.String())
	cleaned := strings.Join(strings.Fields(unescaped), " ")
	for _, punct := range []string{".", ",", "!", "?", ";", ":"} {
		cleaned = strings.ReplaceAll(cleaned, " "+punct, punct)
	}
	return cleaned
}

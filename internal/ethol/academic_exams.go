package ethol

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

type ExamInfo struct {
	Nomor            int    `json:"nomor"`
	Mulai            string `json:"mulai"`
	Selesai          string `json:"selesai"`
	MulaiIndonesia   string `json:"mulai_indonesia"`
	SelesaiIndonesia string `json:"selesai_indonesia"`
}

type ExamItem struct {
	Nomor      int      `json:"nomor"`
	KodeKelas  string   `json:"kode_kelas"`
	Pararel    string   `json:"pararel"`
	Matakuliah any      `json:"matakuliah"`
	Dosen      any      `json:"dosen"`
	Ruang      string   `json:"ruang"`
	Ujian      ExamInfo `json:"ujian"`
}

func (ei ExamItem) CourseName() string {
	return parseCourseNameVal(ei.Matakuliah)
}

func (ei ExamItem) LecturerName() string {
	if ei.Dosen == nil {
		return ""
	}
	if s, ok := ei.Dosen.(string); ok && s != "" {
		return s
	}
	if m, ok := ei.Dosen.(map[string]any); ok {
		nama, _ := m["nama"].(string)
		gelarDpn, _ := m["gelar_dpn"].(string)
		gelarBlk, _ := m["gelar_blk"].(string)
		var b strings.Builder
		if gelarDpn = strings.TrimSpace(gelarDpn); gelarDpn != "" {
			b.WriteString(gelarDpn)
			b.WriteByte(' ')
		}
		if nama = strings.TrimSpace(nama); nama != "" {
			b.WriteString(nama)
		}
		if gelarBlk = strings.TrimSpace(gelarBlk); gelarBlk != "" {
			if b.Len() > 0 {
				b.WriteString(", ")
			}
			b.WriteString(gelarBlk)
		}
		return b.String()
	}
	return ""
}

func (am *AcademicManager) GetExams(ctx context.Context, tahun, semester, jenis int) ([]ExamItem, error) {
	key := fmt.Sprintf("%d-%d-%d", tahun, semester, jenis)

	endpoint := fmt.Sprintf("%s/api/ujian/daftar-ujian?tahun=%d&semester=%d&jenis=%d", am.baseURL, tahun, semester, jenis)
	return cachedList(ctx, am, am.examCache, key, endpoint, "exams", func(a, b ExamItem) int {
		if a.Ujian.Mulai != "" && b.Ujian.Mulai != "" {
			return strings.Compare(a.Ujian.Mulai, b.Ujian.Mulai)
		}
		if a.Ujian.Mulai != "" {
			return -1
		}
		if b.Ujian.Mulai != "" {
			return 1
		}
		return strings.Compare(a.CourseName(), b.CourseName())
	})
}

func (am *AcademicManager) FormatExamsText(ctx context.Context, tahun, semester int) (string, error) {
	var (
		utsItems, uasItems []ExamItem
		errUts, errUas     error
		wg                 sync.WaitGroup
	)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	wg.Add(2)
	go func() {
		defer wg.Done()
		utsItems, errUts = am.GetExams(ctx, tahun, semester, 1)
		if errUts != nil {
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		uasItems, errUas = am.GetExams(ctx, tahun, semester, 2)
		if errUas != nil {
			cancel()
		}
	}()
	wg.Wait()

	if errUts != nil {
		return "", errUts
	}
	if errUas != nil {
		return "", errUas
	}

	return formatExamsText(utsItems, uasItems), nil
}

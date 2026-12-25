package ethol

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

type MaterialItem struct {
	ID               int    `json:"id"`
	Title            string `json:"title"`
	Judul            string `json:"judul"`
	Path             string `json:"path"`
	Tipe             int    `json:"tipe"`
	CreatedIndonesia string `json:"created_indonesia"`
	KuliahID         int    `json:"kuliah_id"`
	CourseName       string `json:"matkul"`
}

func (m MaterialItem) ItemTitle() string {
	if m.Title != "" {
		return m.Title
	}
	return m.Judul
}

type VideoItem = MaterialItem

func (am *AcademicManager) fetchMaterials(ctx context.Context, c Course) ([]MaterialItem, error) {
	materiURL := fmt.Sprintf("%s/api/materi?matakuliah=%d&jenis_schema=%d", am.baseURL, c.Nomor, c.JenisSchema)
	return cachedList(ctx, am, am.materialCache, courseKey{c.Nomor, c.JenisSchema}, materiURL, "materials", nil)
}

func (am *AcademicManager) GetCourseMaterials(ctx context.Context, courses []Course) ([]MaterialItem, error) {
	results, err := courseLists(ctx, am, courses, am.materialCache, am.fetchMaterials)
	if err != nil {
		return nil, err
	}

	return mergeMaterials(courses, results), nil
}

func (am *AcademicManager) fetchVideos(ctx context.Context, c Course) ([]VideoItem, error) {
	videoURL := fmt.Sprintf("%s/api/video?kuliah=%d&jenis_schema=%d", am.baseURL, c.Nomor, c.JenisSchema)
	return cachedList(ctx, am, am.videoCache, courseKey{c.Nomor, c.JenisSchema}, videoURL, "videos", nil)
}

func (am *AcademicManager) GetCourseVideos(ctx context.Context, courses []Course) ([]VideoItem, error) {
	results, err := courseLists(ctx, am, courses, am.videoCache, am.fetchVideos)
	if err != nil {
		return nil, err
	}

	return mergeMaterials(courses, results), nil
}

func mergeMaterials(courses []Course, results [][]MaterialItem) []MaterialItem {
	all := make([]MaterialItem, 0, listSize(results))
	for i, c := range courses {
		for _, item := range results[i] {
			if item.KuliahID == 0 {
				item.KuliahID = c.Nomor
			}
			if item.CourseName == "" {
				item.CourseName = c.CourseName()
			}
			all = append(all, item)
		}
	}
	return all
}

func (am *AcademicManager) FormatMaterialsText(ctx context.Context, courses []Course) (string, error) {
	if len(courses) == 0 {
		return "📚 <b>MATERI & VIDEO KULIAH</b>\n\nTidak ada mata kuliah yang terdaftar.", nil
	}

	var (
		materials []MaterialItem
		videos    []VideoItem
		errMat    error
		errVid    error
		wg        sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		materials, errMat = am.GetCourseMaterials(ctx, courses)

	}()
	go func() {
		defer wg.Done()
		videos, errVid = am.GetCourseVideos(ctx, courses)

	}()
	wg.Wait()

	if errors.Is(errMat, ErrUnauthorized) || errors.Is(errVid, ErrUnauthorized) {
		return "", ErrUnauthorized
	}
	if errMat != nil && errVid != nil {
		return "", errors.Join(errMat, errVid)
	}
	text := formatMaterialsText(materials, videos, courses)
	if errMat != nil {
		text += "\n⚠️ Materi belum dapat dimuat."
	}
	if errVid != nil {
		text += "\n⚠️ Video belum dapat dimuat."
	}
	return text, nil
}

package ethol

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

type TaskItem struct {
	Title      string `json:"title"`
	Judul      string `json:"judul"`
	Deadline   string `json:"deadline"`
	DeadlineID string `json:"deadline_indonesia"`
	Submission any    `json:"submission_time"`
	Tutup      any    `json:"tutup"`
	KuliahID   int    `json:"kuliah_id"`
	CourseName string `json:"matkul"`
}

func (am *AcademicManager) fetchTasks(ctx context.Context, c Course) ([]TaskItem, error) {
	taskURL := fmt.Sprintf("%s/api/tugas?kuliah=%d&jenisSchema=%d", am.baseURL, c.Nomor, c.JenisSchema)
	return cachedList(ctx, am, am.taskCache, courseKey{c.Nomor, c.JenisSchema}, taskURL, "tasks", nil)
}

func (am *AcademicManager) GetPendingTasks(ctx context.Context, courses []Course) ([]TaskItem, error) {
	results, err := courseLists(ctx, am, courses, am.taskCache, am.fetchTasks)
	if err != nil {
		return nil, err
	}

	pending := make([]TaskItem, 0, listSize(results))
	for i, c := range courses {
		for _, item := range results[i] {
			if isTaskSubmitted(item.Submission) || isTaskClosed(item.Tutup) {
				continue
			}
			if item.Title == "" && item.Judul != "" {
				item.Title = item.Judul
			}
			if item.Deadline == "" && item.DeadlineID != "" {
				item.Deadline = item.DeadlineID
			}
			if item.KuliahID == 0 {
				item.KuliahID = c.Nomor
			}
			if item.CourseName == "" {
				item.CourseName = c.CourseName()
			}
			pending = append(pending, item)
		}
	}

	slices.SortStableFunc(pending, func(a, b TaskItem) int {
		ta, okA := parseTaskDeadline(a.Deadline)
		tb, okB := parseTaskDeadline(b.Deadline)
		if okA && okB {
			return ta.Compare(tb)
		}
		if okA {
			return -1
		}
		if okB {
			return 1
		}
		return strings.Compare(a.Title, b.Title)
	})

	return pending, nil
}

func (am *AcademicManager) FormatTasksText(ctx context.Context, courses []Course) (string, error) {
	tasks, err := am.GetPendingTasks(ctx, courses)
	if err != nil {
		return "", err
	}

	return formatTasksText(tasks), nil
}

func parseTaskDeadline(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" {
		return time.Time{}, false
	}
	s = strings.TrimSuffix(s, " WIB")
	layouts := []string{"02-01-2006 15:04", "02-01-2006 15:04:05", "02-01-2006"}
	if len(s) > 4 && s[4] == '-' {
		layouts = []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02"}
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, WIBLocation); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func isTaskSubmitted(v any) bool {
	if v == nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return val
	case int:
		return val != 0
	case float64:
		return val != 0
	case string:
		s := strings.TrimSpace(val)
		if s == "" || s == "null" || s == "0" || strings.EqualFold(s, "false") {
			return false
		}
		return true
	default:
		return true
	}
}

func isTaskClosed(v any) bool {
	if v == nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return val
	case int:
		return val == 1
	case float64:
		return int(val) == 1
	case string:
		s := strings.TrimSpace(val)
		return s == "1" || strings.EqualFold(s, "true")
	default:
		return false
	}
}

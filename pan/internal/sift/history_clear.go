package sift

import (
	"errors"
	"strings"
)

// HistoryScope names the same filters the library uses for listing rows.
type HistoryScope struct {
	Category string `json:"category"`
	Source   string `json:"source"`
	Search   string `json:"search"`
}

func matchesHistoryRow(category, source, kindFilter, sourceFilter string) bool {
	return matchCategoryFilter(category, kindFilter) && matchSourceFilter(source, sourceFilter)
}

func (h *History) historyClearIDsLocked(scope HistoryScope) ([]int64, error) {
	var rows []HistoryRow
	var err error
	kind := scope.Category
	switch kind {
	case "parses":
		rows, err = h.parseRows(scope.Search, nil, "", 0, true)
		kind = ""
	case "all", "video", "cloud", "bttg":
		rows, err = h.downloadRows(scope.Search, nil, kind, 0, true)
	default:
		return nil, errors.New("无效的资料库分类")
	}
	if err != nil {
		return nil, err
	}
	if scope.Source == "" {
		return nil, errors.New("缺少资料库来源")
	}
	ids := make([]int64, 0)
	for _, row := range rows {
		row.ContentType = InferContentType(row)
		category, source, _ := ClassifyRecord(row)
		if matchesHistoryRow(category, source, kind, scope.Source) {
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
}

func (h *History) PreviewClear(scope HistoryScope) ([]int64, error) {
	if scope.Category != "parses" && strings.TrimSpace(scope.Search) != "" {
		h.SyncSubtitles()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.historyClearIDsLocked(scope)
}

func (h *History) ClearConfirmed(scope HistoryScope, confirmed []int64) (int64, error) {
	if scope.Category != "parses" && strings.TrimSpace(scope.Search) != "" {
		h.SyncSubtitles()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if confirmed == nil {
		return 0, errors.New("缺少已确认的记录")
	}
	matching, err := h.historyClearIDsLocked(scope)
	if err != nil {
		return 0, err
	}
	selected := make(map[int64]bool, len(confirmed))
	for _, id := range confirmed {
		selected[id] = true
	}
	args := make([]any, 0, len(matching))
	for _, id := range matching {
		if selected[id] {
			args = append(args, id)
		}
	}
	table := "downloads"
	if scope.Category == "parses" {
		table = "parses"
	}
	tx, err := h.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var deleted int64
	for len(args) > 0 {
		n := min(len(args), 500)
		marks := strings.TrimSuffix(strings.Repeat("?,", n), ",")
		chunk := args[:n]
		if table == "downloads" {
			if _, err := tx.Exec("DELETE FROM subtitle_cues WHERE history_id IN ("+marks+")", chunk...); err != nil {
				return 0, err
			}
			if _, err := tx.Exec("DELETE FROM subtitle_files WHERE history_id IN ("+marks+")", chunk...); err != nil {
				return 0, err
			}
		}
		result, err := tx.Exec("DELETE FROM "+table+" WHERE id IN ("+marks+")", chunk...)
		if err != nil {
			return 0, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		deleted += count
		args = args[n:]
	}
	return deleted, tx.Commit()
}

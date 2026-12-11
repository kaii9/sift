package sift

import (
	"encoding/json"
	"errors"
	"time"

	"pandl/internal/queue"
	"pandl/internal/share"
)

func PanHistoryKey(task queue.TaskView) string {
	return "pan:" + task.Provider + ":" + task.ID
}

func panHistoryLabels(task queue.TaskView) (platform, content string) {
	content = "pan"
	switch task.Provider {
	case share.Torrent:
		content = "torrent"
	case "telegram":
		content = "telegram"
	}
	switch task.SourceKind {
	case "bt_magnet":
		return "BT 磁力", content
	case "bt_torrent":
		return "BT 种子", content
	case "tg_channel":
		return "Telegram 频道", content
	case "tg_group":
		return "Telegram 群组", content
	}
	if content == "telegram" {
		return "Telegram", content
	}
	return share.ProviderName(task.Provider), content
}

// RecordPanCompletion commits the archive and its idempotency key together.
// The key survives intentional history deletion so a late replay cannot restore it.
func (h *History) RecordPanCompletion(task queue.TaskView) error {
	if task.ID == "" || task.FilePath == "" || task.Status != queue.StatusCompleted {
		return errors.New("网盘任务还没有完成文件")
	}
	key := PanHistoryKey(task)
	platform, content := panHistoryLabels(task)
	files, err := json.Marshal(task.OwnedFiles)
	if err != nil {
		return err
	}
	completedAt := task.FinishedAt
	if completedAt == 0 {
		completedAt = time.Now().UnixMilli()
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	section := h.platformSection(platform)
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec("INSERT INTO pan_history_commits (vkey) VALUES (?) ON CONFLICT(vkey) DO NOTHING", key)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 0 {
		// An older UI may already have archived this exact queue task.
		_, err = tx.Exec(`INSERT INTO downloads
			(vkey, title, platform, filepath, package_dir, size, ts, section_id, kind, count, content_type, owned_files)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, 'pan', ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM downloads WHERE vkey=?)`,
			key, task.Name, platform, task.FilePath, task.PackageDir, max(0, task.Size),
			float64(completedAt)/1000, section, max(1, task.Files), content, string(files), key)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

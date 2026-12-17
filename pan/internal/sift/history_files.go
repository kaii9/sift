package sift

import (
	"encoding/json"
	"errors"
	"fmt"

	"pandl/internal/fsutil"
)

func (h *History) DownloadReferences(excludeID int64, excludeKey string) ([]fsutil.DownloadReference, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rows, err := h.db.Query(`SELECT COALESCE(filepath,''), owned_files FROM downloads WHERE id<>? AND (?='' OR vkey<>?)`, excludeID, excludeKey, excludeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []fsutil.DownloadReference
	for rows.Next() {
		var primary, manifest string
		if err := rows.Scan(&primary, &manifest); err != nil {
			return nil, err
		}
		files, err := decodeOwnedFiles(manifest)
		if err != nil {
			return nil, err
		}
		refs = append(refs, fsutil.DownloadReference{Files: append(files, primary)})
	}
	return refs, rows.Err()
}

func decodeOwnedFiles(manifest string) ([]string, error) {
	if manifest == "" {
		return nil, nil
	}
	var files []string
	err := json.Unmarshal([]byte(manifest), &files)
	return files, err
}

func (h *History) DeleteDownloadFiles(id int64, root string, liveRefs func(string) []fsutil.DownloadReference) ([]string, error) {
	h.mu.Lock()
	var primary, dir, manifest, vkey string
	err := h.db.QueryRow(`SELECT COALESCE(filepath,''), COALESCE(package_dir,''), owned_files, vkey FROM downloads WHERE id=?`, id).Scan(&primary, &dir, &manifest, &vkey)
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	files, err := decodeOwnedFiles(manifest)
	if err != nil {
		return nil, err
	}
	refs, err := h.DownloadReferences(id, "")
	if err != nil {
		return nil, err
	}
	deleted, err := fsutil.RemoveOwnedFiles(primary, dir, root, files, append(refs, liveRefs(vkey)...), TrashFile)
	if err != nil && len(deleted) > 0 {
		remaining := fsutil.RemainingOwnedFiles(primary, files, deleted)
		err = errors.Join(err, h.UpdateOwnedFiles(id, remaining))
	}
	return deleted, err
}

func (h *History) UpdateOwnedFiles(id int64, files []string) error {
	if id <= 0 {
		return nil
	}
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err = h.db.Exec("UPDATE downloads SET owned_files=? WHERE id=?", string(data), id)
	return err
}

func (h *History) UpdateOwnedFilesForKey(key string, files []string) error {
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err = h.db.Exec("UPDATE downloads SET owned_files=? WHERE vkey=?", string(data), key)
	return err
}

func (h *History) DownloadKey(id int64) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var key string
	err := h.db.QueryRow("SELECT vkey FROM downloads WHERE id=?", id).Scan(&key)
	return key, err
}

func (h *History) DeleteDownloadKey(vkey string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, _ = h.db.Exec("DELETE FROM subtitle_cues WHERE history_id IN (SELECT id FROM downloads WHERE vkey=?)", vkey)
	_, _ = h.db.Exec("DELETE FROM subtitle_files WHERE history_id IN (SELECT id FROM downloads WHERE vkey=?)", vkey)
	_, err := h.db.Exec("DELETE FROM downloads WHERE vkey=?", vkey)
	return err
}

// DownloadRecordForServing fetches a download row and its owned file list for
// authenticated remote preview/download. Never accepts arbitrary disk paths.
func (h *History) DownloadRecordForServing(id int64) (*HistoryRow, []string, bool) {
	if id <= 0 {
		return nil, nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var r HistoryRow
	var manifest string
	err := h.db.QueryRow(
		`SELECT id, COALESCE(kind,'video'), COALESCE(NULLIF(custom_title,''), title, ''), COALESCE(platform,''),
		 COALESCE(url,''), COALESCE(filepath,''), COALESCE(package_dir,''), COALESCE(content_type,''), COALESCE(owned_files,'')
		 FROM downloads WHERE id=?`, id,
	).Scan(&r.ID, &r.Kind, &r.Title, &r.Platform, &r.URL, &r.Filepath, &r.PackageDir, &r.ContentType, &manifest)
	if err != nil {
		return nil, nil, false
	}
	files, _ := decodeOwnedFiles(manifest)
	return &r, files, true
}

// FindDownloadID looks up the latest download history ID matching a vkey or exact filepath.
func (h *History) FindDownloadID(vkey, fp string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	var id int64
	if vkey != "" {
		if err := h.db.QueryRow("SELECT id FROM downloads WHERE vkey=? ORDER BY ts DESC LIMIT 1", vkey).Scan(&id); err == nil && id > 0 {
			return id
		}
	}
	if fp != "" {
		if err := h.db.QueryRow("SELECT id FROM downloads WHERE filepath=? ORDER BY ts DESC LIMIT 1", fp).Scan(&id); err == nil && id > 0 {
			return id
		}
	}
	return 0
}

func trashCommandError(output []byte, err error) error {
	return fmt.Errorf("移入废纸篓失败：%w (%s)", err, output)
}

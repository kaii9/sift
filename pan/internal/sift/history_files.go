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
	_, err := h.db.Exec("DELETE FROM downloads WHERE vkey=?", vkey)
	return err
}

func trashCommandError(output []byte, err error) error {
	return fmt.Errorf("移入废纸篓失败：%w (%s)", err, output)
}

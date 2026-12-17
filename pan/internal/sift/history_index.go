package sift

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// DuplicatePeer describes another library record whose primary file has the exact
// same SHA-256 content hash as the current record.
type DuplicatePeer struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Platform    string `json:"platform"`
	SourceKey   string `json:"sourceKey,omitempty"`
	SourceLabel string `json:"sourceLabel,omitempty"`
	Quality     string `json:"quality,omitempty"`
	Filepath    string `json:"filepath,omitempty"`
}

// SubtitleMatch describes a subtitle cue matched by a library search query.
type SubtitleMatch struct {
	Text     string `json:"text"`
	StartSec int    `json:"startSec"`
	StartMS  int64  `json:"startMs"`
	EndMS    int64  `json:"endMs"`
	Timecode string `json:"timecode"`
	Lang     string `json:"lang,omitempty"`
	Filepath string `json:"filepath,omitempty"`
}

var (
	videoFileExts = map[string]bool{
		".mp4": true, ".mkv": true, ".mov": true, ".avi": true,
		".webm": true, ".flv": true, ".m4v": true, ".ts": true, ".wmv": true,
	}
	audioFileExts = map[string]bool{
		".mp3": true, ".m4a": true, ".flac": true, ".wav": true,
		".aac": true, ".ogg": true, ".opus": true, ".wma": true,
	}
	imageFileExts = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".webp": true,
		".gif": true, ".heic": true, ".avif": true, ".bmp": true,
	}
)

// InferMediaContentTypeFromPath inspects filenames, file paths, or HTTP URLs
// and returns "video", "audio", "gallery", or "" when not a recognized media file.
func InferMediaContentTypeFromPath(candidates ...string) string {
	for _, raw := range candidates {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		target := s
		if strings.HasPrefix(strings.ToLower(s), "http://") || strings.HasPrefix(strings.ToLower(s), "https://") {
			if u, err := url.Parse(s); err == nil && u.Path != "" {
				target = u.Path
			}
		}
		ext := strings.ToLower(path.Ext(strings.ReplaceAll(target, "\\", "/")))
		if videoFileExts[ext] {
			return "video"
		}
		if audioFileExts[ext] {
			return "audio"
		}
		if imageFileExts[ext] {
			return "gallery"
		}
	}
	return ""
}

// ComputeFileSHA256 streams a regular non-empty file and returns its lowercase
// hex SHA-256 digest. Returns "" for directories, empty, or unreadable files.
func ComputeFileSHA256(fp string) string {
	if strings.TrimSpace(fp) == "" {
		return ""
	}
	st, err := os.Stat(fp)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 {
		return ""
	}
	f, err := os.Open(fp)
	if err != nil {
		return ""
	}
	defer f.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return ""
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func formatCueTimecode(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	totalSec := ms / 1000
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func isMediaExt(ext string) bool {
	ext = strings.ToLower(ext)
	return videoFileExts[ext] || audioFileExts[ext]
}

func isIndexableSubtitleExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".srt", ".vtt", ".ass", ".ssa", ".lrc":
		return true
	}
	return false
}

// discoverRecordSubtitles finds existing .srt/.vtt/.ass/.ssa/.lrc files owned by
// or adjacent to a download record without bleeding across sibling records that
// share a flat download folder.
func discoverRecordSubtitles(primaryPath, packageDir string, ownedFiles []string) []string {
	return discoverRecordSubtitlesCached(primaryPath, packageDir, ownedFiles, nil)
}

type cachedDirListing struct {
	entries    []os.DirEntry
	mediaCount int
	err        error
}

func discoverRecordSubtitlesCached(primaryPath, packageDir string, ownedFiles []string, dirCache map[string]cachedDirListing) []string {
	seen := map[string]bool{}
	var out []string
	addIfExists := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if !isIndexableSubtitleExt(filepath.Ext(p)) {
			return
		}
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		st, err := os.Stat(clean)
		if err != nil || !st.Mode().IsRegular() || st.Size() > maxIndexableSubtitleBytes {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}

	for _, f := range ownedFiles {
		addIfExists(f)
	}

	dir := ""
	if primaryPath != "" {
		dir = filepath.Dir(primaryPath)
	}
	if dir == "" || dir == "." {
		dir = strings.TrimSpace(packageDir)
	}
	if dir == "" {
		return out
	}
	cleanDir := filepath.Clean(dir)
	var listing cachedDirListing
	if dirCache != nil {
		if cached, ok := dirCache[cleanDir]; ok {
			listing = cached
		} else {
			entries, err := os.ReadDir(cleanDir)
			mc := 0
			if err == nil {
				for _, ent := range entries {
					if !ent.IsDir() && isMediaExt(filepath.Ext(ent.Name())) {
						mc++
					}
				}
			}
			listing = cachedDirListing{entries: entries, mediaCount: mc, err: err}
			dirCache[cleanDir] = listing
		}
	} else {
		entries, err := os.ReadDir(cleanDir)
		mc := 0
		if err == nil {
			for _, ent := range entries {
				if !ent.IsDir() && isMediaExt(filepath.Ext(ent.Name())) {
					mc++
				}
			}
		}
		listing = cachedDirListing{entries: entries, mediaCount: mc, err: err}
	}
	if listing.err != nil {
		return out
	}

	stem := ""
	if primaryPath != "" {
		base := filepath.Base(primaryPath)
		stem = strings.TrimSuffix(base, filepath.Ext(base))
	}

	// If this is a dedicated per-task package directory (at most 1 media file),
	// any subtitle file inside belongs to it.
	dedicatedDir := packageDir != "" && cleanDir == filepath.Clean(packageDir) && listing.mediaCount <= 1

	for _, ent := range listing.entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if !isIndexableSubtitleExt(ext) {
			continue
		}
		if stem != "" {
			if strings.HasPrefix(name, stem+".") || strings.EqualFold(name, stem+ext) {
				addIfExists(filepath.Join(cleanDir, name))
				continue
			}
		}
		if dedicatedDir {
			addIfExists(filepath.Join(cleanDir, name))
		}
	}
	return out
}

type subtitleFileMeta struct {
	filePath string
	size     int64
	mtimeNS  int64
}

type downloadSubTarget struct {
	id         int64
	filepath   string
	packageDir string
	ownedFiles []string
}

// SyncSubtitles incrementally backfills new subtitle files, updates modified
// subtitle files, and purges cues for moved or deleted subtitle files.
func (h *History) SyncSubtitles() {
	h.syncSubMu.Lock()
	defer h.syncSubMu.Unlock()

	h.mu.Lock()
	rows, err := h.db.Query(`SELECT id, COALESCE(filepath,''), COALESCE(package_dir,''), COALESCE(owned_files,'') FROM downloads`)
	if err != nil {
		h.mu.Unlock()
		return
	}
	var targets []downloadSubTarget
	for rows.Next() {
		var t downloadSubTarget
		var manifest string
		if rows.Scan(&t.id, &t.filepath, &t.packageDir, &manifest) == nil {
			t.ownedFiles, _ = decodeOwnedFiles(manifest)
			targets = append(targets, t)
		}
	}
	_ = rows.Close()

	indexed := map[int64]map[string]subtitleFileMeta{}
	srows, err := h.db.Query(`SELECT history_id, file_path, size, mtime_ns FROM subtitle_files`)
	if err == nil {
		for srows.Next() {
			var hid int64
			var m subtitleFileMeta
			if srows.Scan(&hid, &m.filePath, &m.size, &m.mtimeNS) == nil {
				if indexed[hid] == nil {
					indexed[hid] = map[string]subtitleFileMeta{}
				}
				indexed[hid][m.filePath] = m
			}
		}
		_ = srows.Close()
	}
	h.mu.Unlock()

	type subUpdate struct {
		historyID int64
		filePath  string
		lang      string
		size      int64
		mtimeNS   int64
		cues      []SubtitleCue
	}
	type subRemoval struct {
		historyID int64
		filePath  string
	}

	var updates []subUpdate
	var removals []subRemoval
	validIDs := make(map[int64]bool, len(targets))
	dirCache := make(map[string]cachedDirListing, len(targets))

	for _, t := range targets {
		validIDs[t.id] = true
		existing := indexed[t.id]
		found := discoverRecordSubtitlesCached(t.filepath, t.packageDir, t.ownedFiles, dirCache)
		foundSet := make(map[string]bool, len(found))

		for _, fp := range found {
			foundSet[fp] = true
			st, err := os.Stat(fp)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			prev, ok := existing[fp]
			if ok && prev.size == st.Size() && prev.mtimeNS == st.ModTime().UnixNano() {
				continue
			}
			cues, err := ParseSubtitleFileForSearch(fp)
			if err != nil {
				if ok {
					removals = append(removals, subRemoval{historyID: t.id, filePath: fp})
				}
				continue
			}
			updates = append(updates, subUpdate{
				historyID: t.id,
				filePath:  fp,
				lang:      subtitleLangFromFilename(fp),
				size:      st.Size(),
				mtimeNS:   st.ModTime().UnixNano(),
				cues:      cues,
			})
		}

		for oldPath := range existing {
			if !foundSet[oldPath] {
				removals = append(removals, subRemoval{historyID: t.id, filePath: oldPath})
			}
		}
	}

	// Also clean up any orphaned subtitle_files entries whose parent download no longer exists
	for hid, files := range indexed {
		if !validIDs[hid] {
			for fp := range files {
				removals = append(removals, subRemoval{historyID: hid, filePath: fp})
			}
		}
	}

	if len(updates) == 0 && len(removals) == 0 {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	tx, err := h.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()

	stmtInsertCue, err := tx.Prepare(`INSERT INTO subtitle_cues (history_id, file_path, lang, start_ms, end_ms, text, text_lower) VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		return
	}
	defer stmtInsertCue.Close()

	for _, rem := range removals {
		_, _ = tx.Exec(`DELETE FROM subtitle_cues WHERE history_id=? AND file_path=?`, rem.historyID, rem.filePath)
		_, _ = tx.Exec(`DELETE FROM subtitle_files WHERE history_id=? AND file_path=?`, rem.historyID, rem.filePath)
	}
	for _, upd := range updates {
		// Verify parent download still exists (avoid resurrecting a deleted record's cues)
		var exists int
		if err := tx.QueryRow(`SELECT 1 FROM downloads WHERE id=?`, upd.historyID).Scan(&exists); err != nil {
			continue
		}
		_, _ = tx.Exec(`DELETE FROM subtitle_cues WHERE history_id=? AND file_path=?`, upd.historyID, upd.filePath)
		_, _ = tx.Exec(
			`INSERT OR REPLACE INTO subtitle_files (history_id, file_path, lang, size, mtime_ns) VALUES (?,?,?,?,?)`,
			upd.historyID, upd.filePath, upd.lang, upd.size, upd.mtimeNS,
		)
		for _, c := range upd.cues {
			txt := strings.TrimSpace(c.Text)
			if txt == "" {
				continue
			}
			_, _ = stmtInsertCue.Exec(upd.historyID, upd.filePath, upd.lang, c.StartMS, c.EndMS, txt, strings.ToLower(txt))
		}
	}
	_ = tx.Commit()
}

// syncSubtitlesForRecord indexes subtitles for a single newly saved download record.
func (h *History) syncSubtitlesForRecord(id int64, primaryPath, packageDir string, ownedFiles []string) {
	if id <= 0 {
		return
	}
	found := discoverRecordSubtitles(primaryPath, packageDir, ownedFiles)
	if len(found) == 0 {
		return
	}
	type parsedFile struct {
		path    string
		lang    string
		size    int64
		mtimeNS int64
		cues    []SubtitleCue
	}
	var parsed []parsedFile
	for _, fp := range found {
		st, err := os.Stat(fp)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		cues, err := ParseSubtitleFileForSearch(fp)
		if err != nil {
			continue
		}
		parsed = append(parsed, parsedFile{
			path:    fp,
			lang:    subtitleLangFromFilename(fp),
			size:    st.Size(),
			mtimeNS: st.ModTime().UnixNano(),
			cues:    cues,
		})
	}
	if len(parsed) == 0 {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	tx, err := h.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	stmtInsertCue, err := tx.Prepare(`INSERT INTO subtitle_cues (history_id, file_path, lang, start_ms, end_ms, text, text_lower) VALUES (?,?,?,?,?,?,?)`)
	if err != nil {
		return
	}
	defer stmtInsertCue.Close()
	for _, pf := range parsed {
		_, _ = tx.Exec(`DELETE FROM subtitle_cues WHERE history_id=? AND file_path=?`, id, pf.path)
		_, _ = tx.Exec(
			`INSERT OR REPLACE INTO subtitle_files (history_id, file_path, lang, size, mtime_ns) VALUES (?,?,?,?,?)`,
			id, pf.path, pf.lang, pf.size, pf.mtimeNS,
		)
		for _, c := range pf.cues {
			txt := strings.TrimSpace(c.Text)
			if txt == "" {
				continue
			}
			_, _ = stmtInsertCue.Exec(id, pf.path, pf.lang, c.StartMS, c.EndMS, txt, strings.ToLower(txt))
		}
	}
	_ = tx.Commit()
}

// backfillMissingContentHashes computes SHA-256 digests lazily ONLY for legacy
// download rows that share a non-zero byte size with at least one other record
// in the library. Unique-sized legacy files are never read from disk.
func (h *History) backfillMissingContentHashes() {
	h.mu.Lock()
	var probe int
	if err := h.db.QueryRow(`SELECT 1 FROM downloads WHERE COALESCE(filepath,'')<>'' AND COALESCE(content_sha256,'')='' LIMIT 1`).Scan(&probe); err != nil {
		h.mu.Unlock()
		return
	}
	rows, err := h.db.Query(`SELECT id, filepath, COALESCE(size,0), COALESCE(content_sha256,'') FROM downloads WHERE COALESCE(filepath,'')<>''`)
	if err != nil {
		h.mu.Unlock()
		return
	}
	type item struct {
		id   int64
		fp   string
		size int64
		sha  string
	}
	var all []item
	hasMissing := false
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.fp, &it.size, &it.sha) == nil {
			if it.sha == "" {
				hasMissing = true
			}
			all = append(all, it)
		}
	}
	_ = rows.Close()
	h.mu.Unlock()

	if !hasMissing {
		return
	}

	// Build size frequency table using DB size (falling back to metadata-only os.Stat when size<=0).
	sizeCounts := make(map[int64]int, len(all))
	for i := range all {
		if all[i].size <= 0 {
			if st, err := os.Stat(all[i].fp); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
				all[i].size = st.Size()
			}
		}
		if all[i].size > 0 {
			sizeCounts[all[i].size]++
		}
	}

	type computed struct {
		id  int64
		sha string
	}
	var done []computed
	for _, it := range all {
		if it.sha != "" || it.size <= 0 || sizeCounts[it.size] < 2 {
			continue
		}
		if sha := ComputeFileSHA256(it.fp); sha != "" {
			done = append(done, computed{id: it.id, sha: sha})
		}
	}
	if len(done) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	tx, err := h.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	for _, d := range done {
		_, _ = tx.Exec(`UPDATE downloads SET content_sha256=? WHERE id=? AND COALESCE(content_sha256,'')=''`, d.sha, d.id)
	}
	_ = tx.Commit()
}

// populateDuplicates annotates each HistoryRow with byte-identical sibling records
// sharing the exact same non-empty SHA-256 digest. Never modifies or merges files.
func (h *History) populateDuplicates(rows []HistoryRow) {
	if len(rows) == 0 {
		return
	}
	h.backfillMissingContentHashes()

	// Refresh content_sha256 on returned rows that were just backfilled
	needIDs := make([]any, 0)
	rowByID := make(map[int64]int, len(rows))
	for i := range rows {
		rowByID[rows[i].ID] = i
		if rows[i].ContentHash == "" {
			needIDs = append(needIDs, rows[i].ID)
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if len(needIDs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(needIDs)), ",")
		if qrows, err := h.db.Query(`SELECT id, COALESCE(content_sha256,'') FROM downloads WHERE id IN (`+marks+`)`, needIDs...); err == nil {
			for qrows.Next() {
				var id int64
				var sha string
				if qrows.Scan(&id, &sha) == nil && sha != "" {
					if idx, ok := rowByID[id]; ok {
						rows[idx].ContentHash = sha
					}
				}
			}
			_ = qrows.Close()
		}
	}

	hashSet := map[string]bool{}
	var hashArgs []any
	for i := range rows {
		if sha := rows[i].ContentHash; sha != "" && !hashSet[sha] {
			hashSet[sha] = true
			hashArgs = append(hashArgs, sha)
		}
	}
	if len(hashArgs) == 0 {
		return
	}

	peersByHash := map[string][]DuplicatePeer{}
	for len(hashArgs) > 0 {
		n := min(len(hashArgs), 400)
		chunk := hashArgs[:n]
		hashArgs = hashArgs[n:]
		marks := strings.TrimSuffix(strings.Repeat("?,", n), ",")
		q := `SELECT id, COALESCE(NULLIF(custom_title,''), title, ''), COALESCE(platform,''), COALESCE(url,''),
		      COALESCE(quality,''), COALESCE(filepath,''), COALESCE(kind,'video'), COALESCE(content_type,''), content_sha256
		      FROM downloads WHERE content_sha256 IN (` + marks + `) ORDER BY ts DESC`
		qrows, err := h.db.Query(q, chunk...)
		if err != nil {
			continue
		}
		for qrows.Next() {
			var r HistoryRow
			var sha string
			if qrows.Scan(&r.ID, &r.Title, &r.Platform, &r.URL, &r.Quality, &r.Filepath, &r.Kind, &r.ContentType, &sha) == nil {
				r.ContentType = InferContentType(r)
				_, sKey, sLabel := ClassifyRecord(r)
				peersByHash[sha] = append(peersByHash[sha], DuplicatePeer{
					ID:          r.ID,
					Title:       r.Title,
					Platform:    r.Platform,
					SourceKey:   sKey,
					SourceLabel: sLabel,
					Quality:     r.Quality,
					Filepath:    r.Filepath,
				})
			}
		}
		_ = qrows.Close()
	}

	for i := range rows {
		sha := rows[i].ContentHash
		if sha == "" {
			continue
		}
		group := peersByHash[sha]
		if len(group) <= 1 {
			continue
		}
		var dups []DuplicatePeer
		for _, peer := range group {
			if peer.ID != rows[i].ID {
				dups = append(dups, peer)
			}
		}
		if len(dups) > 0 {
			rows[i].Duplicates = dups
		}
	}
}

// attachSubtitleMatches populates matched subtitle cues and timecodes for each
// returned history row when a non-empty search query is active.
func (h *History) attachSubtitleMatches(rows []HistoryRow, search string) {
	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" || len(rows) == 0 {
		return
	}
	like := likeArg(q)
	ids := make([]any, 0, len(rows))
	idxByID := make(map[int64]int, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
		idxByID[rows[i].ID] = i
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	for len(ids) > 0 {
		n := min(len(ids), 400)
		chunk := ids[:n]
		ids = ids[n:]
		marks := strings.TrimSuffix(strings.Repeat("?,", n), ",")
		args := make([]any, 0, n+1)
		args = append(args, chunk...)
		args = append(args, like)
		srows, err := h.db.Query(
			`SELECT history_id, file_path, lang, start_ms, end_ms, text
			 FROM subtitle_cues
			 WHERE history_id IN (`+marks+`) AND text_lower LIKE ? ESCAPE '\'
			 ORDER BY history_id, start_ms ASC, id ASC`,
			args...,
		)
		if err != nil {
			continue
		}
		for srows.Next() {
			var hid, startMS, endMS int64
			var fp, lang, text string
			if srows.Scan(&hid, &fp, &lang, &startMS, &endMS, &text) == nil {
				idx, ok := idxByID[hid]
				if !ok || len(rows[idx].SubtitleMatches) >= 5 {
					continue
				}
				rows[idx].SubtitleMatches = append(rows[idx].SubtitleMatches, SubtitleMatch{
					Text:     text,
					StartSec: int(startMS / 1000),
					StartMS:  startMS,
					EndMS:    endMS,
					Timecode: formatCueTimecode(startMS),
					Lang:     lang,
					Filepath: fp,
				})
			}
		}
		_ = srows.Close()
	}
}

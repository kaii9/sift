package sift

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const historySchema = 11

type HistoryRow struct {
	ID              int64           `json:"id"`
	Title           string          `json:"title"`
	OrigTitle       string          `json:"orig_title,omitempty"`
	Platform        string          `json:"platform"`
	Uploader        string          `json:"uploader"`
	URL             string          `json:"url"`
	Quality         string          `json:"quality,omitempty"`
	Info            string          `json:"info,omitempty"`
	Filepath        string          `json:"filepath,omitempty"`
	PackageDir      string          `json:"packageDir,omitempty"`
	Size            int64           `json:"size"`
	TS              float64         `json:"ts"`
	SectionID       *int64          `json:"section_id,omitempty"`
	Kind            string          `json:"kind"`
	Count           int             `json:"count"`
	Thumb           string          `json:"thumb,omitempty"`
	ContentType     string          `json:"contentType"`
	Category        string          `json:"category,omitempty"`
	SourceKey       string          `json:"sourceKey,omitempty"`
	SourceLabel     string          `json:"sourceLabel,omitempty"`
	ThumbKey        string          `json:"thumbKey,omitempty"`
	ThumbData       string          `json:"thumbData,omitempty"`
	Exists          bool            `json:"exists"`
	PKey            string          `json:"pkey,omitempty"`
	ContentHash     string          `json:"contentHash,omitempty"`
	Duplicates      []DuplicatePeer `json:"duplicates,omitempty"`
	SubtitleMatches []SubtitleMatch `json:"subtitleMatches,omitempty"`
}

type SourceFacet struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Category string `json:"category"`
	Count    int    `json:"count"`
}

type HistoryFacets struct {
	Total         int            `json:"total"`
	ByCategory    map[string]int `json:"byCategory"`
	ByContentType map[string]int `json:"byContentType,omitempty"`
	Sources       []SourceFacet  `json:"sources"`
}

type HistorySection struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	Platform string `json:"platform"`
	Builtin  int    `json:"builtin"`
	Count    int    `json:"count"`
	Kind     string `json:"kind"`
	Hidden   int    `json:"hidden"`
}

type HistoryLookup struct {
	Quality  string  `json:"quality"`
	Filepath string  `json:"filepath"`
	TS       float64 `json:"ts"`
	Exists   bool    `json:"exists"`
}

var builtinSections = []struct {
	key, name, icon, kind string
}{
	{"bilibili", "B站", "brand_bilibili", "video"},
	{"x", "X", "brand_x", "video"},
	{"youtube", "YouTube", "brand_youtube", "video"},
	{"douyin", "抖音", "brand_douyin", "video"},
	{"kuaishou", "快手", "brand_kuaishou", "video"},
	{"baidu", "百度网盘", "brand_baidupan", "pan"},
	{"quark", "夸克网盘", "brand_quark", "pan"},
	{"pan123", "123云盘", "brand_123pan", "pan"},
	{"mega", "Mega", "brand_mega", "pan"},
	{"telegram", "Telegram", "brand_telegram", "pan"},
	{"torrent", "BT 种子", "magnet", "pan"},
}

var platformKeys = map[string]string{
	"B站": "bilibili", "B站番剧": "bilibili", "X": "x", "YouTube": "youtube",
	"抖音": "douyin", "快手": "kuaishou", "百度网盘": "baidu", "夸克网盘": "quark",
	"123云盘": "pan123", "Mega": "mega", "Telegram": "telegram", "BT 种子": "torrent",
}

// History manages SQLite history.db (Schema v11, WAL mode, 100% compatible with existing DBs).
type History struct {
	mu        sync.Mutex
	syncSubMu sync.Mutex
	db        *sql.DB
	thumbs    *ThumbCache
}

func OpenHistory(dataDir string, thumbs *ThumbCache) (*History, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dataDir, "history.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	h := &History{db: db, thumbs: thumbs}
	if err := h.init(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return h, nil
}

func (h *History) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.db != nil {
		return h.db.Close()
	}
	return nil
}

func (h *History) init() error {
	_, _ = h.db.Exec("PRAGMA busy_timeout=5000")
	_, _ = h.db.Exec("PRAGMA journal_mode=WAL")
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS downloads (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			vkey TEXT NOT NULL, title TEXT, platform TEXT, uploader TEXT, url TEXT,
			quality TEXT, filepath TEXT, size INTEGER, ts REAL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_vkey ON downloads(vkey)`,
		`CREATE TABLE IF NOT EXISTS pan_history_commits (vkey TEXT PRIMARY KEY)`,
		`CREATE TABLE IF NOT EXISTS sections (
			id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, icon TEXT, platform TEXT,
			builtin INTEGER DEFAULT 0, sort INTEGER DEFAULT 0, ts REAL, kind TEXT DEFAULT 'video', hidden INTEGER DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS pan_batches (
			id INTEGER PRIMARY KEY AUTOINCREMENT, provider TEXT, share_id TEXT, title TEXT, url TEXT, save_dir TEXT,
			task_ids TEXT, ts REAL, state TEXT DEFAULT 'active', record_id INTEGER
		)`,
		`CREATE TABLE IF NOT EXISTS parses (
			id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT, pkey TEXT, title TEXT, platform TEXT, uploader TEXT, url TEXT,
			info TEXT, count INTEGER DEFAULT 0, size INTEGER DEFAULT 0, ts REAL, custom_title TEXT, section_id INTEGER,
			thumb TEXT DEFAULT '', content_type TEXT DEFAULT ''
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_parse_key ON parses(pkey)`,
		`CREATE TABLE IF NOT EXISTS subtitle_files (
			history_id INTEGER NOT NULL,
			file_path TEXT NOT NULL,
			lang TEXT NOT NULL DEFAULT '',
			size INTEGER NOT NULL DEFAULT 0,
			mtime_ns INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (history_id, file_path)
		)`,
		`CREATE TABLE IF NOT EXISTS subtitle_cues (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			history_id INTEGER NOT NULL,
			file_path TEXT NOT NULL,
			lang TEXT NOT NULL DEFAULT '',
			start_ms INTEGER NOT NULL,
			end_ms INTEGER NOT NULL,
			text TEXT NOT NULL,
			text_lower TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_subtitle_cues_history ON subtitle_cues(history_id)`,
		`CREATE INDEX IF NOT EXISTS idx_subtitle_cues_file ON subtitle_cues(history_id, file_path)`,
	}
	for _, s := range stmts {
		if _, err := h.db.Exec(s); err != nil {
			return err
		}
	}

	h.ensureColumn("downloads", "section_id", "INTEGER")
	h.ensureColumn("downloads", "custom_title", "TEXT")
	h.ensureColumn("downloads", "kind", "TEXT DEFAULT 'video'")
	h.ensureColumn("downloads", "count", "INTEGER DEFAULT 0")
	h.ensureColumn("downloads", "thumb", "TEXT DEFAULT ''")
	h.ensureColumn("downloads", "content_type", "TEXT DEFAULT ''")
	h.ensureColumn("downloads", "package_dir", "TEXT DEFAULT ''")
	if err := h.ensureColumn("downloads", "owned_files", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := h.ensureColumn("downloads", "content_sha256", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	h.ensureColumn("sections", "kind", "TEXT DEFAULT 'video'")
	h.ensureColumn("sections", "hidden", "INTEGER DEFAULT 0")
	h.ensureColumn("parses", "thumb", "TEXT DEFAULT ''")
	h.ensureColumn("parses", "content_type", "TEXT DEFAULT ''")

	_, _ = h.db.Exec("CREATE INDEX IF NOT EXISTS idx_downloads_section ON downloads(section_id)")
	_, _ = h.db.Exec("CREATE INDEX IF NOT EXISTS idx_downloads_sha256 ON downloads(content_sha256)")
	_, _ = h.db.Exec("CREATE INDEX IF NOT EXISTS idx_parses_section ON parses(section_id)")

	// Seed builtin sections if missing
	have := map[string]bool{}
	if rows, err := h.db.Query("SELECT COALESCE(platform,'') FROM sections WHERE builtin=1"); err == nil {
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				have[p] = true
			}
		}
		_ = rows.Close()
	}
	now := float64(time.Now().UnixNano()) / 1e9
	for i, s := range builtinSections {
		if !have[s.key] {
			_, _ = h.db.Exec(
				"INSERT INTO sections (name, icon, platform, builtin, sort, ts, kind) VALUES (?,?,?,1,?,?,?)",
				s.name, s.icon, s.key, i, now, s.kind,
			)
		}
	}
	_, err := h.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", historySchema))
	return err
}

func (h *History) ensureColumn(table, col, colDef string) error {
	rows, err := h.db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == col {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	_, err = h.db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, col, colDef))
	return err
}

func likeArg(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

func (h *History) platformSection(platform string) *int64 {
	key, ok := platformKeys[platform]
	if !ok {
		return nil
	}
	var id int64
	if err := h.db.QueryRow("SELECT id FROM sections WHERE builtin=1 AND platform=?", key).Scan(&id); err == nil {
		return &id
	}
	return nil
}

func (h *History) AddRecord(vkey, title, platform, uploader, url, quality, filepathStr string, size int64, kind string, count int, thumb, contentType string) (int64, error) {
	return h.AddRecordWithPackage(vkey, title, platform, uploader, url, quality, filepathStr, "", size, kind, count, thumb, contentType)
}

func (h *History) AddRecordWithPackage(vkey, title, platform, uploader, url, quality, filepathStr, packageDir string, size int64, kind string, count int, thumb, contentType string, ownedFiles ...string) (int64, error) {
	if kind == "" {
		kind = "video"
	}
	contentHash := ComputeFileSHA256(filepathStr)

	h.mu.Lock()
	var sec sql.NullInt64
	var custom sql.NullString
	err := h.db.QueryRow("SELECT section_id, custom_title FROM downloads WHERE vkey=? ORDER BY ts DESC LIMIT 1", vkey).Scan(&sec, &custom)
	var secArg any
	var customArg any
	if err == nil {
		if sec.Valid {
			secArg = sec.Int64
		}
		if custom.Valid {
			customArg = custom.String
		}
	} else if ps := h.platformSection(platform); ps != nil {
		secArg = *ps
	}

	files, err := json.Marshal(ownedFiles)
	if err != nil {
		h.mu.Unlock()
		return 0, err
	}
	tx, err := h.db.Begin()
	if err != nil {
		h.mu.Unlock()
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM subtitle_cues WHERE history_id IN (SELECT id FROM downloads WHERE vkey=? AND quality=? AND filepath=?)`, vkey, quality, filepathStr); err != nil {
		h.mu.Unlock()
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM subtitle_files WHERE history_id IN (SELECT id FROM downloads WHERE vkey=? AND quality=? AND filepath=?)`, vkey, quality, filepathStr); err != nil {
		h.mu.Unlock()
		return 0, err
	}
	if _, err := tx.Exec("DELETE FROM downloads WHERE vkey=? AND quality=? AND filepath=?", vkey, quality, filepathStr); err != nil {
		h.mu.Unlock()
		return 0, err
	}
	res, err := tx.Exec(
		`INSERT INTO downloads (vkey, title, platform, uploader, url, quality, filepath, package_dir, size, ts, section_id, custom_title, kind, count, thumb, content_type, owned_files, content_sha256)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		vkey, title, platform, uploader, url, quality, filepathStr, packageDir, size, float64(time.Now().UnixNano())/1e9,
		secArg, customArg, kind, count, thumb, contentType, string(files), contentHash,
	)
	if err != nil {
		h.mu.Unlock()
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		h.mu.Unlock()
		return 0, err
	}
	err = tx.Commit()
	h.mu.Unlock()
	if err != nil {
		return 0, err
	}
	h.syncSubtitlesForRecord(id, filepathStr, packageDir, ownedFiles)
	return id, nil
}

func (h *History) AddParse(kind, pkey, title, platform, uploader, url, info string, count int, size int64, thumb, contentType string) (int64, error) {
	if kind == "" {
		kind = "video"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := float64(time.Now().UnixNano()) / 1e9

	var id int64
	var oldThumb, oldCT string
	err := h.db.QueryRow("SELECT id, COALESCE(thumb,''), COALESCE(content_type,'') FROM parses WHERE pkey=?", pkey).Scan(&id, &oldThumb, &oldCT)
	if err == nil {
		if thumb == "" {
			thumb = oldThumb
		}
		if contentType == "" {
			contentType = oldCT
		}
		_, err = h.db.Exec(
			`UPDATE parses SET kind=?, title=?, platform=?, uploader=?, url=?, info=?, count=?, size=?, ts=?, thumb=?, content_type=? WHERE id=?`,
			kind, title, platform, uploader, url, info, count, size, now, thumb, contentType, id,
		)
		return id, err
	}
	var secArg any
	if kind == "pan" {
		if ps := h.platformSection(platform); ps != nil {
			secArg = *ps
		}
	}
	res, err := h.db.Exec(
		`INSERT INTO parses (kind, pkey, title, platform, uploader, url, info, count, size, ts, section_id, thumb, content_type)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		kind, pkey, title, platform, uploader, url, info, count, size, now, secArg, thumb, contentType,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (h *History) Lookup(vkey string) []HistoryLookup {
	h.mu.Lock()
	defer h.mu.Unlock()
	rows, err := h.db.Query("SELECT COALESCE(quality,''), COALESCE(filepath,''), COALESCE(ts,0) FROM downloads WHERE vkey=? ORDER BY ts DESC", vkey)
	if err != nil {
		return []HistoryLookup{}
	}
	defer rows.Close()
	out := []HistoryLookup{}
	for rows.Next() {
		var item HistoryLookup
		if rows.Scan(&item.Quality, &item.Filepath, &item.TS) == nil {
			if item.Filepath != "" {
				_, serr := os.Stat(item.Filepath)
				item.Exists = serr == nil
			}
			out = append(out, item)
		}
	}
	return out
}

func (h *History) Recent(search string, limit int, section *int64, kind string) []HistoryRow {
	return h.RecentFiltered(search, limit, section, kind, "")
}

func (h *History) RecentFiltered(search string, limit int, section *int64, kind, source string) []HistoryRow {
	return h.RecentFilteredWithContentType(search, limit, section, kind, source, "")
}

func (h *History) RecentFilteredWithContentType(search string, limit int, section *int64, kind, source, contentType string) []HistoryRow {
	if limit <= 0 {
		limit = 500
	}
	searchTrim := strings.TrimSpace(search)
	if searchTrim != "" {
		h.SyncSubtitles()
	}
	kindNorm := strings.ToLower(strings.TrimSpace(kind))
	sourceNorm := strings.ToLower(strings.TrimSpace(source))
	ctNorm := strings.ToLower(strings.TrimSpace(contentType))
	needsPostFilter := kindNorm == "cloud" || kindNorm == "bttg" || kindNorm == "video" ||
		(sourceNorm != "" && sourceNorm != "all") || (ctNorm != "" && ctNorm != "all")

	h.mu.Lock()
	raw, err := h.downloadRows(searchTrim, section, kindNorm, limit, needsPostFilter)
	h.mu.Unlock()
	if err != nil {
		return []HistoryRow{}
	}

	out := make([]HistoryRow, 0, min(len(raw), limit))
	for i := range raw {
		raw[i].ContentType = InferContentType(raw[i])
		cat, sKey, sLabel := ClassifyRecord(raw[i])
		raw[i].Category = cat
		raw[i].SourceKey = sKey
		raw[i].SourceLabel = sLabel

		if !matchesHistoryRow(cat, sKey, kindNorm, sourceNorm) {
			continue
		}
		if ctNorm != "" && ctNorm != "all" && !strings.EqualFold(raw[i].ContentType, ctNorm) {
			continue
		}
		if raw[i].Filepath != "" {
			_, serr := os.Stat(raw[i].Filepath)
			raw[i].Exists = serr == nil
		}
		if (raw[i].ContentType == "video" || raw[i].ContentType == "gallery") && h.thumbs != nil {
			seed := firstNonEmpty(raw[i].Thumb, raw[i].URL, raw[i].Filepath)
			raw[i].ThumbKey = ThumbKey(seed)
			raw[i].ThumbData = h.thumbs.ReadCached(raw[i].ThumbKey)
		}
		out = append(out, raw[i])
		if len(out) >= limit {
			break
		}
	}
	h.populateDuplicates(out)
	if searchTrim != "" {
		h.attachSubtitleMatches(out, searchTrim)
	}
	return out
}

func (h *History) downloadRows(search string, section *int64, kindNorm string, limit int, needsPostFilter bool) ([]HistoryRow, error) {
	q := `SELECT id, COALESCE(NULLIF(custom_title, ''), title, ''), COALESCE(platform,''), COALESCE(uploader,''),
	      COALESCE(url,''), COALESCE(quality,''), COALESCE(filepath,''), COALESCE(package_dir,''), COALESCE(size,0), COALESCE(ts,0),
	      section_id, COALESCE(title,''), COALESCE(kind,'video'), COALESCE(count,0), COALESCE(thumb,''), COALESCE(content_type,''),
	      COALESCE(content_sha256,'')
	      FROM downloads`
	var where []string
	var args []any
	if kindNorm == "pan" {
		where = append(where, "COALESCE(kind,'video')=?")
		args = append(args, "pan")
	}
	if search != "" {
		like := likeArg(search)
		likeLower := likeArg(strings.ToLower(search))
		where = append(where, `(title LIKE ? ESCAPE '\' OR custom_title LIKE ? ESCAPE '\' OR uploader LIKE ? ESCAPE '\' OR platform LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM subtitle_cues sc WHERE sc.history_id=downloads.id AND sc.text_lower LIKE ? ESCAPE '\'))`)
		args = append(args, like, like, like, like, likeLower)
	}
	if section != nil {
		if *section == 0 {
			where = append(where, "section_id IS NULL")
		} else {
			where = append(where, "section_id=?")
			args = append(args, *section)
		}
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY ts DESC"
	if !needsPostFilter {
		q += " LIMIT ?"
		args = append(args, limit)
	}

	rows, err := h.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	raw := []HistoryRow{}
	for rows.Next() {
		var r HistoryRow
		var sec sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Title, &r.Platform, &r.Uploader, &r.URL, &r.Quality, &r.Filepath, &r.PackageDir,
			&r.Size, &r.TS, &sec, &r.OrigTitle, &r.Kind, &r.Count, &r.Thumb, &r.ContentType, &r.ContentHash); err != nil {
			return nil, err
		} else {
			if sec.Valid {
				v := sec.Int64
				r.SectionID = &v
			}
			raw = append(raw, r)
		}
	}
	return raw, rows.Err()

}

func (h *History) Parses(search string, limit int, kind string, section *int64) []HistoryRow {
	return h.ParsesFiltered(search, limit, kind, section, "")
}

func (h *History) ParsesFiltered(search string, limit int, kind string, section *int64, source string) []HistoryRow {
	if limit <= 0 {
		limit = 500
	}
	kindNorm := strings.ToLower(strings.TrimSpace(kind))
	sourceNorm := strings.ToLower(strings.TrimSpace(source))
	needsPostFilter := kindNorm != "" && kindNorm != "all" || (sourceNorm != "" && sourceNorm != "all")

	h.mu.Lock()
	raw, err := h.parseRows(search, section, kindNorm, limit, needsPostFilter)
	h.mu.Unlock()
	if err != nil {
		return []HistoryRow{}
	}

	out := make([]HistoryRow, 0, min(len(raw), limit))
	for i := range raw {
		raw[i].ContentType = InferContentType(raw[i])
		cat, sKey, sLabel := ClassifyRecord(raw[i])
		raw[i].Category = cat
		raw[i].SourceKey = sKey
		raw[i].SourceLabel = sLabel

		if !matchesHistoryRow(cat, sKey, kindNorm, sourceNorm) {
			continue
		}
		if (raw[i].ContentType == "video" || raw[i].ContentType == "gallery") && h.thumbs != nil {
			seed := firstNonEmpty(raw[i].Thumb, raw[i].URL)
			raw[i].ThumbKey = ThumbKey(seed)
			raw[i].ThumbData = h.thumbs.ReadCached(raw[i].ThumbKey)
		}
		out = append(out, raw[i])
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (h *History) parseRows(search string, section *int64, kindNorm string, limit int, needsPostFilter bool) ([]HistoryRow, error) {
	q := `SELECT id, COALESCE(kind,'video'), COALESCE(pkey,''), COALESCE(NULLIF(custom_title,''), title, ''),
	      COALESCE(title,''), COALESCE(platform,''), COALESCE(uploader,''), COALESCE(url,''), COALESCE(info,''),
	      COALESCE(count,0), COALESCE(size,0), COALESCE(ts,0), section_id, COALESCE(thumb,''), COALESCE(content_type,'')
	      FROM parses`
	var where []string
	var args []any
	if search != "" {
		like := likeArg(search)
		where = append(where, `(title LIKE ? ESCAPE '\' OR custom_title LIKE ? ESCAPE '\' OR uploader LIKE ? ESCAPE '\' OR platform LIKE ? ESCAPE '\' OR url LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like, like)
	}
	if section != nil {
		if *section == 0 {
			where = append(where, "section_id IS NULL")
		} else {
			where = append(where, "section_id=?")
			args = append(args, *section)
		}
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY ts DESC"
	if !needsPostFilter {
		q += " LIMIT ?"
		args = append(args, limit)
	}

	rows, err := h.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	raw := []HistoryRow{}
	for rows.Next() {
		var r HistoryRow
		var sec sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Kind, &r.PKey, &r.Title, &r.OrigTitle, &r.Platform, &r.Uploader, &r.URL, &r.Info,
			&r.Count, &r.Size, &r.TS, &sec, &r.Thumb, &r.ContentType); err != nil {
			return nil, err
		} else {
			if sec.Valid {
				v := sec.Int64
				r.SectionID = &v
			}
			raw = append(raw, r)
		}
	}
	return raw, rows.Err()

}

func (h *History) Facets(isParse bool) HistoryFacets {
	q := `SELECT COALESCE(platform,''), COALESCE(url,''), COALESCE(kind,'video'), COALESCE(content_type,''), COALESCE(filepath,''), COALESCE(title,'') FROM downloads`
	if isParse {
		q = `SELECT COALESCE(platform,''), COALESCE(url,''), COALESCE(kind,'video'), COALESCE(content_type,''), '', COALESCE(title,'') FROM parses`
	}

	h.mu.Lock()
	rows, err := h.db.Query(q)
	if err != nil {
		h.mu.Unlock()
		return HistoryFacets{ByCategory: map[string]int{}, ByContentType: map[string]int{}, Sources: []SourceFacet{}}
	}
	type lite struct {
		platform, url, kind, ctype, filepath, title string
	}
	var items []lite
	for rows.Next() {
		var it lite
		if rows.Scan(&it.platform, &it.url, &it.kind, &it.ctype, &it.filepath, &it.title) == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()
	h.mu.Unlock()

	byCat := map[string]int{"all": 0, "video": 0, "cloud": 0, "bttg": 0}
	byCT := map[string]int{}
	srcMap := map[string]*SourceFacet{}
	for _, it := range items {
		r := HistoryRow{Platform: it.platform, URL: it.url, Kind: it.kind, ContentType: it.ctype, Filepath: it.filepath, Title: it.title}
		r.ContentType = InferContentType(r)
		cat, sKey, sLabel := ClassifyRecord(r)
		byCat["all"]++
		byCat[cat]++
		byCT[r.ContentType]++
		mk := cat + ":" + sKey
		if f, ok := srcMap[mk]; ok {
			f.Count++
		} else {
			srcMap[mk] = &SourceFacet{Key: sKey, Label: sLabel, Category: cat, Count: 1}
		}
	}
	sources := make([]SourceFacet, 0, len(srcMap))
	for _, f := range srcMap {
		sources = append(sources, *f)
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].Count != sources[j].Count {
			return sources[i].Count > sources[j].Count
		}
		return sources[i].Label < sources[j].Label
	})
	return HistoryFacets{Total: byCat["all"], ByCategory: byCat, ByContentType: byCT, Sources: sources}
}

func (h *History) GetByID(id int64, isParse bool) (*HistoryRow, bool) {
	if id <= 0 {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var r HistoryRow
	if isParse {
		err := h.db.QueryRow(
			`SELECT id, COALESCE(kind,'video'), COALESCE(title,''), COALESCE(platform,''), COALESCE(url,''), COALESCE(content_type,'')
			 FROM parses WHERE id=?`, id,
		).Scan(&r.ID, &r.Kind, &r.Title, &r.Platform, &r.URL, &r.ContentType)
		if err != nil {
			return nil, false
		}
		return &r, true
	}
	err := h.db.QueryRow(
		`SELECT id, COALESCE(kind,'video'), COALESCE(title,''), COALESCE(platform,''), COALESCE(url,''),
		 COALESCE(filepath,''), COALESCE(package_dir,''), COALESCE(content_type,'')
		 FROM downloads WHERE id=?`, id,
	).Scan(&r.ID, &r.Kind, &r.Title, &r.Platform, &r.URL, &r.Filepath, &r.PackageDir, &r.ContentType)
	if err != nil {
		return nil, false
	}
	return &r, true
}

func (h *History) DeleteByFilepath(fp string) {
	if strings.TrimSpace(fp) == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, _ = h.db.Exec("DELETE FROM subtitle_cues WHERE history_id IN (SELECT id FROM downloads WHERE filepath=?)", fp)
	_, _ = h.db.Exec("DELETE FROM subtitle_files WHERE history_id IN (SELECT id FROM downloads WHERE filepath=?)", fp)
	_, _ = h.db.Exec("DELETE FROM downloads WHERE filepath=?", fp)
}

func (h *History) Counts() map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	qInt := func(sqlStr string, args ...any) int {
		var n int
		_ = h.db.QueryRow(sqlStr, args...).Scan(&n)
		return n
	}
	return map[string]int{
		"downloads": qInt("SELECT COUNT(*) FROM downloads"),
		"video":     qInt("SELECT COUNT(*) FROM downloads WHERE COALESCE(kind,'video')='video'"),
		"pan":       qInt("SELECT COUNT(*) FROM downloads WHERE COALESCE(kind,'video')='pan'"),
		"parses":    qInt("SELECT COUNT(*) FROM parses"),
	}
}

func (h *History) Sections(kind string) []HistorySection {
	q := `SELECT s.id, s.name, COALESCE(s.icon,''), COALESCE(s.platform,''), COALESCE(s.builtin,0),
	      (SELECT COUNT(*) FROM downloads d WHERE d.section_id=s.id) +
	      (SELECT COUNT(*) FROM parses p WHERE p.section_id=s.id),
	      COALESCE(s.kind,'video'), COALESCE(s.hidden,0) FROM sections s`
	var args []any
	if kind != "" {
		q += " WHERE COALESCE(s.kind,'video')=?"
		args = append(args, kind)
	}
	q += " ORDER BY s.builtin DESC, s.sort, s.id"

	h.mu.Lock()
	defer h.mu.Unlock()
	rows, err := h.db.Query(q, args...)
	if err != nil {
		return []HistorySection{}
	}
	defer rows.Close()
	out := []HistorySection{}
	for rows.Next() {
		var s HistorySection
		if rows.Scan(&s.ID, &s.Name, &s.Icon, &s.Platform, &s.Builtin, &s.Count, &s.Kind, &s.Hidden) == nil {
			out = append(out, s)
		}
	}
	return out
}

func (h *History) Delete(id int64, isParse bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if isParse {
		_, err := h.db.Exec("DELETE FROM parses WHERE id=?", id)
		return err
	}
	_, _ = h.db.Exec("DELETE FROM subtitle_cues WHERE history_id=?", id)
	_, _ = h.db.Exec("DELETE FROM subtitle_files WHERE history_id=?", id)
	_, err := h.db.Exec("DELETE FROM downloads WHERE id=?", id)
	return err
}

func (h *History) Rename(id int64, title string, isParse bool) {
	t := strings.TrimSpace(title)
	var val any
	if t != "" {
		val = t
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if isParse {
		_, _ = h.db.Exec("UPDATE parses SET custom_title=? WHERE id=?", val, id)
		return
	}
	var vkey string
	if h.db.QueryRow("SELECT vkey FROM downloads WHERE id=?", id).Scan(&vkey) == nil {
		_, _ = h.db.Exec("UPDATE downloads SET custom_title=? WHERE vkey=?", val, vkey)
	}
}

func (h *History) UpdateThumb(id int64, thumb string, isParse bool) {
	if thumb == "" || id <= 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if isParse {
		_, _ = h.db.Exec("UPDATE parses SET thumb=? WHERE id=?", thumb, id)
	} else {
		_, _ = h.db.Exec("UPDATE downloads SET thumb=? WHERE id=?", thumb, id)
	}
}

func (h *History) CreateSection(name, kind string) (int64, error) {
	if strings.TrimSpace(name) == "" {
		name = "新建分区"
	}
	if kind == "" {
		kind = "video"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var sortOrder int
	_ = h.db.QueryRow("SELECT COALESCE(MAX(sort),0)+1 FROM sections").Scan(&sortOrder)
	res, err := h.db.Exec(
		"INSERT INTO sections (name, icon, platform, builtin, sort, ts, kind) VALUES (?,?,NULL,0,?,?,?)",
		strings.TrimSpace(name), "folder", sortOrder, float64(time.Now().UnixNano())/1e9, kind,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (h *History) DeleteSection(id int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	var builtin int
	if h.db.QueryRow("SELECT COALESCE(builtin,0) FROM sections WHERE id=?", id).Scan(&builtin) != nil || builtin != 0 {
		return false
	}
	_, _ = h.db.Exec("UPDATE downloads SET section_id=NULL WHERE section_id=?", id)
	_, _ = h.db.Exec("UPDATE parses SET section_id=NULL WHERE section_id=?", id)
	_, _ = h.db.Exec("DELETE FROM sections WHERE id=?", id)
	return true
}

func (h *History) Move(ids []int64, sectionID *int64, isParse bool) {
	if len(ids) == 0 {
		return
	}
	var secArg any
	if sectionID != nil {
		secArg = *sectionID
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	table := "downloads"
	if isParse {
		table = "parses"
	}
	for _, id := range ids {
		_, _ = h.db.Exec(fmt.Sprintf("UPDATE %s SET section_id=? WHERE id=?", table), secArg, id)
	}
}

func InferContentType(r HistoryRow) string {
	plat := strings.ToLower(r.Platform)
	rawCT := strings.ToLower(strings.TrimSpace(r.ContentType))
	isDirect := containsAny(plat, "直链", "direct")

	// Direct HTTP media links (including legacy DB rows saved with content_type='pan')
	// keep their source as "直链" while resolving their actual media content type.
	if isDirect && (rawCT == "" || rawCT == "pan") {
		if mediaCT := InferMediaContentTypeFromPath(r.Filepath, r.URL, r.Title); mediaCT != "" {
			return mediaCT
		}
	}

	switch rawCT {
	case "video", "gallery", "audio", "pan", "torrent", "telegram", "collection":
		return rawCT
	}
	u := strings.ToLower(r.URL)
	kind := strings.ToLower(r.Kind)
	qual := strings.ToLower(r.Quality + " " + r.Info)

	if strings.Contains(plat, "telegram") || strings.Contains(u, "t.me/") {
		return "telegram"
	}
	if strings.Contains(plat, "bt") || strings.Contains(plat, "种子") || strings.Contains(plat, "磁力") || strings.Contains(plat, "torrent") ||
		strings.HasPrefix(u, "magnet:") || strings.HasSuffix(u, ".torrent") {
		return "torrent"
	}
	if kind == "pan" || containsAny(plat, "百度网盘", "夸克", "123", "mega", "baidu", "quark", "pan123", "直链", "direct") {
		return "pan"
	}
	if strings.Contains(qual, "图") || (r.Count > 1 && kind != "pan") {
		return "gallery"
	}
	if containsAny(qual, "仅音频", "mp3", "m4a", "flac", "opus", "无损音频") {
		return "audio"
	}
	if containsAny(qual, "合集", "播放列表", "收藏夹", "列表") {
		return "collection"
	}
	return "video"
}

// ClassifyRecord 将历史记录归一化到 (主分类, 来源键, 来源中文名)，供资料库细粒度筛选使用。
// 主分类：video（视频与图文） / cloud（网盘） / bttg（BT 与 Telegram）
func ClassifyRecord(r HistoryRow) (category, sourceKey, sourceLabel string) {
	ct := InferContentType(r)
	plat := strings.TrimSpace(r.Platform)
	pl := strings.ToLower(plat)
	u := strings.ToLower(strings.TrimSpace(r.URL))

	// 1. BT / Telegram
	if ct == "telegram" || strings.Contains(pl, "telegram") || strings.Contains(u, "t.me/") {
		switch {
		case strings.Contains(plat, "群"):
			return "bttg", "tg_group", "Telegram 群组"
		case strings.Contains(plat, "频道"):
			return "bttg", "tg_channel", "Telegram 频道"
		default:
			return "bttg", "tg_channel", "Telegram"
		}
	}
	if ct == "torrent" || strings.Contains(pl, "bt") || strings.Contains(plat, "种子") || strings.Contains(plat, "磁力") || strings.Contains(pl, "torrent") || strings.HasPrefix(u, "magnet:") || strings.HasSuffix(u, ".torrent") {
		if strings.Contains(plat, "磁力") || strings.HasPrefix(u, "magnet:") {
			return "bttg", "bt_magnet", "BT 磁力"
		}
		return "bttg", "bt_torrent", "BT 种子"
	}

	// 2. 直链：按实际内容类型归类（直链视频/音频/图片归入 video，其余文件归入 cloud），来源始终保留「直链」
	if containsAny(pl, "直链", "direct") {
		if ct == "video" || ct == "audio" || ct == "gallery" {
			return "video", "direct", "直链"
		}
		return "cloud", "direct", "直链"
	}

	// 3. 网盘
	if ct == "pan" || strings.ToLower(r.Kind) == "pan" || containsAny(pl, "百度", "baidu", "夸克", "quark", "123", "mega") {
		switch {
		case containsAny(pl, "百度", "baidu"):
			return "cloud", "baidu", "百度网盘"
		case containsAny(pl, "夸克", "quark"):
			return "cloud", "quark", "夸克网盘"
		case containsAny(pl, "123", "pan123"):
			return "cloud", "pan123", "123云盘"
		case containsAny(pl, "mega"):
			return "cloud", "mega", "Mega"
		default:
			lbl := firstNonEmpty(plat, "其他网盘")
			return "cloud", "cloud:" + strings.ToLower(lbl), lbl
		}
	}

	// 3. 视频与图文来源网站
	switch {
	case containsAny(pl, "b站", "bilibili", "b23.tv") || strings.Contains(u, "bilibili.com") || strings.Contains(u, "b23.tv"):
		return "video", "bilibili", "B站"
	case containsAny(pl, "youtube") || strings.Contains(u, "youtube.com") || strings.Contains(u, "youtu.be"):
		return "video", "youtube", "YouTube"
	case containsAny(pl, "抖音", "douyin") || strings.Contains(u, "douyin.com"):
		return "video", "douyin", "抖音"
	case containsAny(pl, "小红书", "xiaohongshu", "xhs") || strings.Contains(u, "xiaohongshu.com") || strings.Contains(u, "xhslink.com"):
		return "video", "xiaohongshu", "小红书"
	case pl == "x" || containsAny(pl, "twitter") || strings.Contains(u, "x.com/") || strings.Contains(u, "twitter.com/"):
		return "video", "x", "X"
	case containsAny(pl, "tiktok") || strings.Contains(u, "tiktok.com"):
		return "video", "tiktok", "TikTok"
	case containsAny(pl, "快手", "kuaishou") || strings.Contains(u, "kuaishou.com"):
		return "video", "kuaishou", "快手"
	case containsAny(pl, "instagram") || strings.Contains(u, "instagram.com"):
		return "video", "instagram", "Instagram"
	case containsAny(pl, "微博", "weibo") || strings.Contains(u, "weibo.com"):
		return "video", "weibo", "微博"
	case containsAny(pl, "vimeo") || strings.Contains(u, "vimeo.com"):
		return "video", "vimeo", "Vimeo"
	case containsAny(pl, "reddit") || strings.Contains(u, "reddit.com"):
		return "video", "reddit", "Reddit"
	case containsAny(pl, "twitch") || strings.Contains(u, "twitch.tv"):
		return "video", "twitch", "Twitch"
	case containsAny(pl, "facebook") || strings.Contains(u, "facebook.com"):
		return "video", "facebook", "Facebook"
	case pl == "" || pl == "网页" || pl == "generic" || pl == "未知":
		return "video", "web", "网页/其他"
	default:
		return "video", "site:" + pl, plat
	}
}

func matchCategoryFilter(cat, filter string) bool {
	switch filter {
	case "", "all":
		return true
	case "pan":
		return cat == "cloud" || cat == "bttg"
	default:
		return cat == filter
	}
}

func matchSourceFilter(sourceKey, filter string) bool {
	if filter == "" || filter == "all" {
		return true
	}
	if filter == "telegram" {
		return sourceKey == "tg_channel" || sourceKey == "tg_group" || sourceKey == "telegram"
	}
	if filter == "bt" {
		return sourceKey == "bt_magnet" || sourceKey == "bt_torrent"
	}
	return strings.EqualFold(sourceKey, filter)
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

package sift

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestHistoryClearConfirmedMatchesPreview(t *testing.T) {
	h, err := OpenHistory(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	insert := func(key, title, platform, kind string) int64 {
		t.Helper()
		id, err := h.AddRecord(key, title, platform, "", "", "", "", 0, kind, 1, "", kind)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	for i := range 520 {
		insert(fmt.Sprint(i), "保留范围内", "夸克网盘", "pan")
	}
	other := insert("other", "保留范围内", "百度网盘", "pan")
	insert("other-query", "无关文件", "夸克网盘", "pan")
	insert("video", "保留范围内", "B站", "video")
	scope := HistoryScope{Category: "cloud", Source: "quark", Search: "保留范围"}
	ids, err := h.PreviewClear(scope)
	if len(ids) != 520 || err != nil {
		t.Fatalf("预览：%d %v", len(ids), err)
	}
	if _, err := h.ClearConfirmed(HistoryScope{}, ids); err == nil {
		t.Fatal("空范围必须报错")
	}
	afterPreview := insert("new", "保留范围内", "夸克网盘", "pan")
	last := ids[len(ids)-1]
	_, err = h.db.Exec(fmt.Sprintf(`CREATE TRIGGER reject_delete BEFORE DELETE ON downloads
		WHEN old.id=%d BEGIN SELECT RAISE(ABORT,'test'); END`, last))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.ClearConfirmed(scope, append(ids, other)); err == nil || h.Counts()["downloads"] != 524 {
		t.Fatalf("分批删除必须回滚：%v, %v", err, h.Counts())
	}
	if _, err := h.db.Exec("DROP TRIGGER reject_delete"); err != nil {
		t.Fatal(err)
	}
	if count, err := h.ClearConfirmed(scope, append(ids, other)); count != 520 || err != nil {
		t.Fatalf("执行清空：%d %v", count, err)
	}
	if matches, err := h.PreviewClear(scope); len(matches) != 1 || matches[0] != afterPreview || err != nil {
		t.Fatalf("预览后的记录应保留：%v %v", matches, err)
	}
	if total := h.Counts()["downloads"]; total != 4 {
		t.Fatalf("其他筛选的记录应保留，剩余 %d", total)
	}
}

func TestHistoryUpgradesOwnedFilesColumn(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "legacy.mp4")
	if _, err := h.AddRecord("old", "旧记录", "B站", "", "", "", legacy, 1, "video", 1, "", "video"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec("ALTER TABLE downloads DROP COLUMN owned_files; PRAGMA user_version=8"); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	h, err = OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var version int
	if err := h.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != historySchema {
		t.Fatalf("Schema %d: %v", version, err)
	}
	refs, err := h.DownloadReferences(0, "")
	if err != nil || len(refs) != 1 || len(refs[0].Files) != 1 || refs[0].Files[0] != legacy {
		t.Fatalf("旧文件引用：%+v %v", refs, err)
	}
}

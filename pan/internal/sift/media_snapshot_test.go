package sift

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestAddDownloadReturnsSnapshot(t *testing.T) {
	dir := t.TempDir()
	history, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	ctx, stopBase := context.WithCancel(context.Background())
	done := make(chan struct{}, 1)
	m := &MediaEngine{
		settings: LoadSettings(dir), secrets: NewSecretStore(dir), hist: history,
		dataDir: dir, baseCtx: ctx, stopBase: stopBase, limiter: NewDynamicLimiter(1),
		tasks:  map[int64]*MediaTask{},
		videos: map[string]*ParsedVideo{"post": {Title: "测试", Options: []QualityOption{{Kind: "gallery", Format: "gallery+md"}}}},
		emit: func(event string, _ any) {
			if event == "taskDone" {
				done <- struct{}{}
			}
		},
	}
	defer m.Shutdown()
	task, err := m.AddDownload(DownloadRequest{VideoID: "post", OutDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(task); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("图文任务未完成")
	}
	if task.Status != "queued" {
		t.Fatalf("创建快照被修改：%s", task.Status)
	}
	if latest := m.ListTasks()[0]; latest.Status != "done" || latest.Rev <= task.Rev {
		t.Fatalf("任务版本或完成状态错误：%s rev=%d", latest.Status, latest.Rev)
	}
}

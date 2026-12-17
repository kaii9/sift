package sift

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const mediaQueueVersion = 1

// Pin choices that affect the output or its name. Network and account settings
// are always read from the current configuration.
type mediaOutputSettings struct {
	FilenameTemplate string
	EmbedCover       bool
	BurnDanmaku      bool
	DanmakuFPS       int
	Danmaku4K60      bool
	KeepOriginal     bool
	SubLangs         string
	CloudKeepLocal   bool
}

func captureOutputSettings(s Settings) mediaOutputSettings {
	return mediaOutputSettings{
		FilenameTemplate: s.FilenameTemplate, EmbedCover: s.EmbedCover,
		BurnDanmaku: s.BurnDanmaku, DanmakuFPS: s.DanmakuFPS,
		Danmaku4K60: s.Danmaku4K60, KeepOriginal: s.KeepOriginal,
		SubLangs: s.SubLangs, CloudKeepLocal: s.CloudKeepLocal,
	}
}

func (o mediaOutputSettings) apply(s Settings) Settings {
	s.FilenameTemplate, s.EmbedCover = o.FilenameTemplate, o.EmbedCover
	s.BurnDanmaku, s.DanmakuFPS, s.Danmaku4K60 = o.BurnDanmaku, o.DanmakuFPS, o.Danmaku4K60
	s.KeepOriginal, s.SubLangs, s.CloudKeepLocal = o.KeepOriginal, o.SubLangs, o.CloudKeepLocal
	return s
}

type savedMediaQueue struct {
	Version int              `json:"version"`
	Seq     int64            `json:"sequence"`
	Tasks   []savedMediaTask `json:"tasks"`
}

type savedMediaTask struct {
	Task           MediaTask           `json:"task"`
	VKey           string              `json:"vkey"`
	Option         QualityOption       `json:"option"`
	Output         mediaOutputSettings `json:"output"`
	Stream         mediaStreamChoice   `json:"stream,omitempty"`
	Precise        bool                `json:"precise,omitempty"`
	CloudUpload    bool                `json:"cloudUpload,omitempty"`
	Sniffed        bool                `json:"sniffed,omitempty"`
	BiliCID        int64               `json:"biliCid,omitempty"`
	OrigLang       string              `json:"origLang,omitempty"`
	RemovedOutputs []string            `json:"removedOutputs,omitempty"`
	NativeOutput   *nativeMediaOutput  `json:"nativeOutput,omitempty"`
}

func (m *MediaEngine) taskStorePath() string {
	return filepath.Join(m.dataDir, "media-tasks.dat")
}

// saveTasksLocked uses the same atomic, encrypted storage as account data.
// Only recovery inputs are stored, so transient stream URLs and cookies expire normally.
func (m *MediaEngine) saveTasksLocked() error {
	state := savedMediaQueue{Version: mediaQueueVersion, Seq: m.seq.Load()}
	for _, id := range m.taskOrder {
		task := m.tasks[id]
		cp := snapshotTaskLocked(task)
		cp.ThumbData, cp.Speed, cp.ETA = "", 0, nil
		switch {
		case cp.Status == "done" || cp.Status == "exists":
		case cp.stopReason == "pause":
			setStoppedState(&cp, "paused")
		case cp.stopReason == "cancel":
			setStoppedState(&cp, "canceled")
		}
		state.Tasks = append(state.Tasks, savedMediaTask{
			Task: cp, VKey: task.vkey, Option: task.option, Output: task.outputSettings,
			Stream: task.streamChoice, Precise: task.precise, CloudUpload: task.cloudUpload,
			Sniffed: task.sniffed, BiliCID: task.biliCID, OrigLang: task.origLang, RemovedOutputs: cp.removedOutputs,
			NativeOutput: task.nativeOutput,
		})
	}
	if err := m.secrets.WriteJSON(m.taskStorePath(), state); err != nil {
		return fmt.Errorf("保存媒体下载任务失败：%w", err)
	}
	return nil
}

func (m *MediaEngine) LoadSavedTasks() error {
	var state savedMediaQueue
	if err := m.secrets.ReadJSON(m.taskStorePath(), &state); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if state.Version != mediaQueueVersion {
		return fmt.Errorf("不支持的媒体下载队列版本 %d", state.Version)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq.Store(max(m.seq.Load(), state.Seq))
	for _, saved := range state.Tasks {
		task := saved.Task
		id := task.NumericID
		if id <= 0 || task.ID != fmt.Sprintf("vid-%d", id) || m.tasks[id] != nil ||
			!filepath.IsAbs(task.OutDir) || task.OutDir != task.PackageDir {
			return errors.New("保存的媒体下载任务数据不完整")
		}
		m.seq.Store(max(m.seq.Load(), id))
		task.vkey, task.option, task.outputSettings = saved.VKey, saved.Option, saved.Output
		task.precise, task.cloudUpload, task.biliCID, task.origLang = saved.Precise, saved.CloudUpload, saved.BiliCID, saved.OrigLang
		task.sniffed, task.streamChoice = saved.Sniffed, saved.Stream
		task.removedOutputs = saved.RemovedOutputs
		task.nativeOutput = saved.NativeOutput
		task.refreshNative = strings.HasPrefix(task.option.Format, "native-") || task.option.Kind == "gallery"
		task.revived = true
		switch task.Status {
		case "running", "merging", "queued":
			setStoppedState(&task, "queued")
			task.Stage = "重启后等待继续下载"
		case "done", "exists":
			// Clearing a history record also removes its completed transfer.
			if task.HistoryID > 0 && m.hist != nil {
				if _, exists := m.hist.GetByID(task.HistoryID, false); !exists {
					continue
				}
			}
		case "paused", "failed", "canceled":
		default:
			return fmt.Errorf("未知的媒体任务状态 %q", task.Status)
		}
		task.Rev++
		m.tasks[id] = &task
		m.taskOrder = append(m.taskOrder, id)
	}
	return nil
}

func (m *MediaEngine) StartSavedTasks() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return
	}
	for _, id := range slices.Backward(m.taskOrder) {
		task := m.tasks[id]
		if task.Status == "queued" && task.doneCh == nil {
			m.startTaskLocked(task)
		}
	}
}

func setStoppedState(t *MediaTask, status string) {
	t.Status, t.StatusText, t.Stage = status, statusTextMap[status], statusTextMap[status]
	t.Speed, t.ETA = 0, nil
}

type nativeMediaOutput struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// Check a previously staged rename without claiming a same-name file that
// appeared while the task was stopped.
func (o *nativeMediaOutput) finalizedIn(dir string) bool {
	if filepath.Dir(o.Path) != dir {
		return false
	}
	if _, err := os.Lstat(o.Path + ".part"); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	info, err := os.Lstat(o.Path)
	return err == nil && info.Mode().IsRegular() && info.Size() == o.Size && info.ModTime().Equal(o.ModTime)
}

type mediaStreamChoice struct {
	FormatID string
	Tag      string
	Ext      string
	Width    int
	Height   int
}

func streamChoice(s DirectStream) mediaStreamChoice {
	return mediaStreamChoice{s.FormatID, s.Tag, s.Ext, s.Width, s.Height}
}

func nativeStreamIndex(format string) (int, bool) {
	raw, ok := strings.CutPrefix(format, "native-stream:")
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(raw)
	return i, err == nil && i >= 0
}

func (m *MediaEngine) refreshNativeSource(parent context.Context, t *MediaTask, proxy string) error {
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	cookies := LoadAllCookies(m.secrets, m.dataDir, nil)
	result, err := TryNativeExtractBeforeYtdlp(ctx, t.URL, proxy, cookies)
	if result == nil && ctx.Err() == nil {
		fallback, fallbackErr := TryNativeExtractFallback(ctx, t.URL, proxy, cookies)
		if fallback != nil || err == nil {
			result, err = fallback, fallbackErr
		}
	}
	if err != nil {
		return err
	}
	if result == nil {
		return errors.New("无法重新获取原媒体，请重新解析链接")
	}
	return m.applyRefreshedSource(t, result)
}

func (m *MediaEngine) applyRefreshedSource(t *MediaTask, result *NativeExtractResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.vkey != "" && result.VKey != t.vkey {
		return errors.New("原链接已指向其他内容，无法续传")
	}
	switch {
	case t.option.Kind == "gallery" && !result.IsGallery:
		return errors.New("原链接不再返回图文内容")
	case t.option.Format == "native-bgm" && result.BGM == nil:
		return errors.New("原音频已不可用")
	}
	if _, native := nativeStreamIndex(t.option.Format); native {
		index := slices.IndexFunc(result.Streams, func(s DirectStream) bool {
			return streamChoice(s) == t.streamChoice
		})
		if index == -1 {
			return errors.New("原清晰度已不可用，请重新解析并选择清晰度")
		}
		t.option.Format = fmt.Sprintf("native-stream:%d", index)
	}
	t.postMeta, t.galleryImages = result.Post, result.Images
	t.nativeStreams, t.nativeBGM = result.Streams, result.BGM
	t.Thumbnail = firstNonEmpty(result.Thumbnail, t.Thumbnail)
	t.extraHeaders = result.ExtraHeaders
	t.refreshNative = false
	return nil
}

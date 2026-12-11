package sift

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DynamicLimiter bounds concurrent tasks with a runtime-adjustable limit and context-cancelable waiting.
type DynamicLimiter struct {
	mu     sync.Mutex
	cond   *sync.Cond
	active int
	limit  int
}

func NewDynamicLimiter(limit int) *DynamicLimiter {
	if limit < 1 {
		limit = 1
	}
	if limit > 10 {
		limit = 10
	}
	l := &DynamicLimiter{limit: limit}
	l.cond = sync.NewCond(&l.mu)
	return l
}

// Acquire waits until an execution slot is available or ctx is canceled.
func (l *DynamicLimiter) Acquire(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	stopWake := context.AfterFunc(ctx, func() {
		l.mu.Lock()
		l.cond.Broadcast()
		l.mu.Unlock()
	})
	defer stopWake()

	l.mu.Lock()
	defer l.mu.Unlock()
	for l.active >= l.limit {
		if ctx.Err() != nil {
			return false
		}
		l.cond.Wait()
	}
	if ctx.Err() != nil {
		return false
	}
	l.active++
	return true
}

func (l *DynamicLimiter) Release() {
	l.mu.Lock()
	if l.active > 0 {
		l.active--
	}
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *DynamicLimiter) SetLimit(limit int) {
	if limit < 1 {
		limit = 1
	}
	if limit > 10 {
		limit = 10
	}
	l.mu.Lock()
	l.limit = limit
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *DynamicLimiter) Limit() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limit
}

func (l *DynamicLimiter) Active() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active
}

// ---------------------------------------------------------------- Bilibili Danmaku Burn-in

type BurnDanmakuOptions struct {
	FPS          int
	Allow4K60    bool
	KeepOriginal bool
}

// ProbeVideoMedia inspects width, height, and duration (seconds) using bundled ffprobe.
func ProbeVideoMedia(ctx context.Context, videoPath string) (width, height int, duration float64) {
	fp := FindBinary("ffprobe")
	if fp == "" || videoPath == "" {
		return 0, 0, 0
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pctx, fp,
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height",
		"-show_entries", "format=duration",
		"-of", "json",
		videoPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, 0
	}
	var parsed struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if json.Unmarshal(out, &parsed) != nil {
		return 0, 0, 0
	}
	if len(parsed.Streams) > 0 {
		width = parsed.Streams[0].Width
		height = parsed.Streams[0].Height
	}
	if parsed.Format.Duration != "" {
		if d, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && d > 0 {
			duration = d
		}
	}
	return width, height, duration
}

// BurnDanmakuVideo hard-subs an ASS danmaku track into a video using bundled FFmpeg (libass).
// On macOS it tries Apple VideoToolbox hardware acceleration first and falls back to libx264 automatically.
func BurnDanmakuVideo(
	ctx context.Context,
	videoPath, assPath string,
	opts BurnDanmakuOptions,
	onProgress func(pct int),
) (string, error) {
	ff := FindBinary("ffmpeg")
	if ff == "" {
		return "", errors.New("未找到 FFmpeg，无法烧录弹幕")
	}
	if videoPath == "" || assPath == "" {
		return "", errors.New("缺少视频或弹幕文件路径")
	}
	assBytes, err := os.ReadFile(assPath)
	if err != nil || len(assBytes) == 0 {
		return "", fmt.Errorf("读取弹幕文件失败：%v", err)
	}
	absVideo, err := filepath.Abs(videoPath)
	if err != nil {
		absVideo = videoPath
	}

	// Copy ASS into an ASCII temporary working directory so libass filter arg `ass=filename=dm.ass`
	// never breaks on Unicode, spaces, colons, brackets, or Windows drive letters.
	tmpDir, err := os.MkdirTemp("", "sift-danmaku-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	if err := os.WriteFile(filepath.Join(tmpDir, "dm.ass"), assBytes, 0o644); err != nil {
		return "", err
	}

	w, h, dur := ProbeVideoMedia(ctx, absVideo)
	targetFPS := opts.FPS
	if targetFPS < 0 {
		targetFPS = 0
	}
	if targetFPS > 120 {
		targetFPS = 120
	}
	if (w >= 3840 || h >= 2160) && !opts.Allow4K60 && targetFPS > 30 {
		targetFPS = 30
	}

	vf := "ass=filename=dm.ass"
	if targetFPS > 0 {
		vf = fmt.Sprintf("fps=%d,ass=filename=dm.ass", targetFPS)
	}

	stem := strings.TrimSuffix(absVideo, filepath.Ext(absVideo))
	outPath := stem + " [弹幕版].mp4"
	partPath := outPath + ".part"
	_ = os.Remove(partPath)

	encoders := [][]string{}
	if runtime.GOOS == "darwin" {
		encoders = append(encoders, []string{"-c:v", "h264_videotoolbox", "-q:v", "68", "-pix_fmt", "yuv420p"})
	}
	encoders = append(encoders, []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-pix_fmt", "yuv420p"})

	var lastErr error
	for _, encArgs := range encoders {
		_ = os.Remove(partPath)
		args := []string{
			"-y",
			"-hide_banner",
			"-loglevel", "error",
			"-i", absVideo,
			"-vf", vf,
		}
		args = append(args, encArgs...)
		args = append(args,
			"-c:a", "copy",
			"-movflags", "+faststart",
			"-f", "mp4",
			"-progress", "pipe:1",
			"-nostats",
			partPath,
		)
		if err := runFFmpegBurn(ctx, ff, tmpDir, args, dur, onProgress); err == nil {
			if st, serr := os.Stat(partPath); serr == nil && st.Size() > 0 {
				if rerr := os.Rename(partPath, outPath); rerr != nil {
					_ = os.Remove(partPath)
					return "", rerr
				}
				return outPath, nil
			}
			lastErr = errors.New("烧录产物为空")
		} else {
			lastErr = err
			if ctx.Err() != nil {
				_ = os.Remove(partPath)
				return "", ctx.Err()
			}
		}
	}
	_ = os.Remove(partPath)
	if lastErr == nil {
		lastErr = errors.New("FFmpeg 弹幕烧录失败")
	}
	return "", lastErr
}

func runFFmpegBurn(ctx context.Context, ff, workDir string, args []string, durSec float64, onProgress func(pct int)) error {
	cmd := exec.CommandContext(ctx, ff, args...)
	cmd.Dir = workDir
	cmd.Env = buildToolEnv(filepath.Dir(ff), "")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return err
	}

	lastPct := -1
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if durSec > 0 && strings.HasPrefix(line, "out_time_us=") {
			if us, err := strconv.ParseInt(strings.TrimPrefix(line, "out_time_us="), 10, 64); err == nil && us > 0 {
				pct := int(math.Min(99, math.Max(0, math.Round((float64(us)/1e6)/durSec*100))))
				if pct != lastPct {
					lastPct = pct
					if onProgress != nil {
						onProgress(pct)
					}
				}
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	return nil
}

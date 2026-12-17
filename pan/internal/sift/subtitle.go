package sift

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"pandl/internal/fsutil"
)

// SubtitleCue represents a single timed subtitle entry in milliseconds.
type SubtitleCue struct {
	StartMS int64
	EndMS   int64
	Text    string
}

var (
	reSubTimestamp = regexp.MustCompile(`^(?:(\d{1,3}):)?(\d{2}):(\d{2})[,.](\d{1,3})$`)
	reASSTags      = regexp.MustCompile(`\{[^}]*\}`)
	reLRCTimeTag   = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)
)

const maxIndexableSubtitleBytes = 10 << 20 // 10 MiB safety cap per indexed subtitle file

func parseTimestampMS(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	m := reSubTimestamp.FindStringSubmatch(s)
	if len(m) != 5 {
		return 0, false
	}
	var hours int64
	if m[1] != "" {
		v, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, false
		}
		hours = v
	}
	mins, err1 := strconv.ParseInt(m[2], 10, 64)
	secs, err2 := strconv.ParseInt(m[3], 10, 64)
	msStr := m[4]
	for len(msStr) < 3 {
		msStr += "0"
	}
	ms, err3 := strconv.ParseInt(msStr[:3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || mins >= 60 || secs >= 60 {
		return 0, false
	}
	return ((hours*60+mins)*60+secs)*1000 + ms, true
}

func formatTimestampMS(ms int64, sep byte) string {
	if ms < 0 {
		ms = 0
	}
	hours := ms / 3600000
	ms %= 3600000
	mins := ms / 60000
	ms %= 60000
	secs := ms / 1000
	rem := ms % 1000
	return fmt.Sprintf("%02d:%02d:%02d%c%03d", hours, mins, secs, sep, rem)
}

func normalizeSubtitleText(raw string) string {
	raw = strings.TrimPrefix(raw, "\ufeff")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	return raw
}

func parseTimingLine(line string) (startMS, endMS int64, ok bool) {
	left, right, found := strings.Cut(line, "-->")
	if !found {
		return 0, 0, false
	}
	s, ok1 := parseTimestampMS(strings.TrimSpace(left))
	// VTT cues may have trailing alignment/position settings after the end timestamp.
	rightFields := strings.Fields(strings.TrimSpace(right))
	if len(rightFields) == 0 {
		return 0, 0, false
	}
	e, ok2 := parseTimestampMS(rightFields[0])
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return s, e, true
}

// ParseSRT parses an SRT document into cues. Non-empty files without any valid
// cue timing lines return an error so corrupted subtitles are never silently ignored.
func ParseSRT(raw string) ([]SubtitleCue, error) {
	norm := strings.TrimSpace(normalizeSubtitleText(raw))
	if norm == "" {
		return nil, nil
	}
	lines := strings.Split(norm, "\n")
	var cues []SubtitleCue
	i := 0
	for i < len(lines) {
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i >= len(lines) {
			break
		}
		// Collect one block until the next blank line
		startIdx := i
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			i++
		}
		block := lines[startIdx:i]
		timingIdx := -1
		var startMS, endMS int64
		for idx, ln := range block {
			if s, e, ok := parseTimingLine(ln); ok {
				timingIdx = idx
				startMS, endMS = s, e
				break
			}
		}
		if timingIdx < 0 {
			return nil, fmt.Errorf("无效的 SRT 字幕块：%q", strings.TrimSpace(block[0]))
		}
		textLines := block[timingIdx+1:]
		text := strings.TrimRight(strings.Join(textLines, "\n"), " \t\n")
		if strings.TrimSpace(text) == "" {
			continue
		}
		cues = append(cues, SubtitleCue{StartMS: startMS, EndMS: endMS, Text: text})
	}
	return cues, nil
}

// ParseVTT parses a WebVTT document into cues.
func ParseVTT(raw string) ([]SubtitleCue, error) {
	norm := strings.TrimSpace(normalizeSubtitleText(raw))
	if norm == "" {
		return nil, nil
	}
	lines := strings.Split(norm, "\n")
	if !strings.HasPrefix(strings.TrimSpace(lines[0]), "WEBVTT") {
		return nil, errors.New("缺少 WEBVTT 文件头")
	}
	var cues []SubtitleCue
	i := 1
	for i < len(lines) {
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i >= len(lines) {
			break
		}
		startIdx := i
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			i++
		}
		block := lines[startIdx:i]
		head := strings.TrimSpace(block[0])
		if strings.HasPrefix(head, "NOTE") || strings.HasPrefix(head, "STYLE") || strings.HasPrefix(head, "REGION") {
			continue
		}
		timingIdx := -1
		var startMS, endMS int64
		for idx, ln := range block {
			if s, e, ok := parseTimingLine(ln); ok {
				timingIdx = idx
				startMS, endMS = s, e
				break
			}
		}
		if timingIdx < 0 {
			// Metadata header lines right after WEBVTT (e.g. Kind: captions) may appear in the first block
			if startIdx <= 2 && strings.Contains(head, ":") {
				continue
			}
			return nil, fmt.Errorf("无效的 VTT 字幕块：%q", head)
		}
		text := strings.TrimRight(strings.Join(block[timingIdx+1:], "\n"), " \t\n")
		if strings.TrimSpace(text) == "" {
			continue
		}
		cues = append(cues, SubtitleCue{StartMS: startMS, EndMS: endMS, Text: text})
	}
	return cues, nil
}

// ParseSubtitleFile parses a local .srt or .vtt file into timed cues (used for clipping).
func ParseSubtitleFile(path string) ([]SubtitleCue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".srt":
		return ParseSRT(string(data))
	case ".vtt":
		return ParseVTT(string(data))
	default:
		return nil, fmt.Errorf("暂不支持裁剪 %s 格式字幕", filepath.Ext(path))
	}
}

// ParseASS parses ASS/SSA Dialogue events into timed cues, stripping override tags like {\move(...)}.
func ParseASS(raw string) ([]SubtitleCue, error) {
	norm := normalizeSubtitleText(raw)
	lines := strings.Split(norm, "\n")
	startCol, endCol, textCol := 1, 2, 9
	inEvents := false
	var cues []SubtitleCue

	parseASSTime := func(s string) (int64, bool) {
		s = strings.TrimSpace(s)
		parts := strings.Split(s, ":")
		if len(parts) != 3 {
			return 0, false
		}
		h, err1 := strconv.ParseInt(parts[0], 10, 64)
		m, err2 := strconv.ParseInt(parts[1], 10, 64)
		secStr, fracStr, _ := strings.Cut(parts[2], ".")
		sec, err3 := strconv.ParseInt(secStr, 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || m < 0 || m >= 60 || sec < 0 || sec >= 60 {
			return 0, false
		}
		var ms int64
		if fracStr != "" {
			for len(fracStr) < 3 {
				fracStr += "0"
			}
			v, err4 := strconv.ParseInt(fracStr[:3], 10, 64)
			if err4 != nil {
				return 0, false
			}
			ms = v
		}
		return ((h*60+m)*60+sec)*1000 + ms, true
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inEvents = strings.EqualFold(trimmed, "[Events]")
			continue
		}
		if !inEvents {
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "Format:"); ok {
			fields := strings.Split(rest, ",")
			for idx, f := range fields {
				switch strings.ToLower(strings.TrimSpace(f)) {
				case "start":
					startCol = idx
				case "end":
					endCol = idx
				case "text":
					textCol = idx
				}
			}
			continue
		}
		rest, ok := strings.CutPrefix(trimmed, "Dialogue:")
		if !ok {
			continue
		}
		fields := strings.SplitN(rest, ",", textCol+1)
		if len(fields) <= textCol || startCol >= len(fields) || endCol >= len(fields) {
			continue
		}
		startMS, ok1 := parseASSTime(fields[startCol])
		endMS, ok2 := parseASSTime(fields[endCol])
		if !ok1 || !ok2 {
			continue
		}
		text := reASSTags.ReplaceAllString(fields[textCol], "")
		text = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(text)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		cues = append(cues, SubtitleCue{StartMS: startMS, EndMS: endMS, Text: text})
	}
	return cues, nil
}

// ParseLRC parses timed lyrics (.lrc) into cues, supporting multiple timestamps per line.
func ParseLRC(raw string) ([]SubtitleCue, error) {
	norm := normalizeSubtitleText(raw)
	lines := strings.Split(norm, "\n")
	var cues []SubtitleCue
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		matches := reLRCTimeTag.FindAllStringSubmatch(trimmed, -1)
		if len(matches) == 0 {
			continue
		}
		text := strings.TrimSpace(reLRCTimeTag.ReplaceAllString(trimmed, ""))
		if text == "" {
			continue
		}
		for _, m := range matches {
			mins, err1 := strconv.ParseInt(m[1], 10, 64)
			secs, err2 := strconv.ParseInt(m[2], 10, 64)
			if err1 != nil || err2 != nil || secs >= 60 {
				continue
			}
			var ms int64
			if m[3] != "" {
				frac := m[3]
				for len(frac) < 3 {
					frac += "0"
				}
				if v, err3 := strconv.ParseInt(frac[:3], 10, 64); err3 == nil {
					ms = v
				}
			}
			startMS := (mins*60+secs)*1000 + ms
			cues = append(cues, SubtitleCue{StartMS: startMS, EndMS: startMS + 5000, Text: text})
		}
	}
	// Sort by start time and cap each cue's end at the next cue's start when consecutive
	for i := 1; i < len(cues); i++ {
		for j := i; j > 0 && cues[j].StartMS < cues[j-1].StartMS; j-- {
			cues[j], cues[j-1] = cues[j-1], cues[j]
		}
	}
	for i := 0; i+1 < len(cues); i++ {
		if cues[i+1].StartMS > cues[i].StartMS {
			cues[i].EndMS = cues[i+1].StartMS
		}
	}
	return cues, nil
}

// ParseSubtitleFileForSearch parses .srt, .vtt, .ass, .ssa, and .lrc files for full-text search
// indexing, enforcing a per-file size ceiling to protect SQLite from oversized dumps.
func ParseSubtitleFileForSearch(path string) ([]SubtitleCue, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxIndexableSubtitleBytes {
		return nil, fmt.Errorf("字幕文件超过索引体积上限 (%d bytes)", st.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".srt":
		return ParseSRT(string(data))
	case ".vtt":
		return ParseVTT(string(data))
	case ".ass", ".ssa":
		return ParseASS(string(data))
	case ".lrc":
		return ParseLRC(string(data))
	default:
		return nil, fmt.Errorf("不支持索引 %s 格式字幕", filepath.Ext(path))
	}
}

// ClipSubtitleCues intersects every cue with [clipStartSec, clipEndSec], drops
// non-overlapping or zero-duration cues, and shifts timestamps by -clipStartSec.
func ClipSubtitleCues(cues []SubtitleCue, clipStartSec, clipEndSec float64) []SubtitleCue {
	clipStartMS := int64(math.Round(clipStartSec * 1000))
	clipEndMS := int64(math.Round(clipEndSec * 1000))
	if clipEndMS <= clipStartMS {
		return nil
	}
	out := make([]SubtitleCue, 0, len(cues))
	for _, c := range cues {
		if c.EndMS <= c.StartMS {
			continue
		}
		s := max(c.StartMS, clipStartMS)
		e := min(c.EndMS, clipEndMS)
		if e <= s {
			continue
		}
		out = append(out, SubtitleCue{
			StartMS: s - clipStartMS,
			EndMS:   e - clipStartMS,
			Text:    c.Text,
		})
	}
	return out
}

// FormatSRT formats cues into standard 1-indexed SRT content.
func FormatSRT(cues []SubtitleCue) string {
	var b strings.Builder
	for i, c := range cues {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n",
			i+1,
			formatTimestampMS(c.StartMS, ','),
			formatTimestampMS(c.EndMS, ','),
			c.Text,
		)
	}
	return b.String()
}

// FormatVTT formats cues into standard WebVTT content.
func FormatVTT(cues []SubtitleCue) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n")
	for _, c := range cues {
		fmt.Fprintf(&b, "\n%s --> %s\n%s\n",
			formatTimestampMS(c.StartMS, '.'),
			formatTimestampMS(c.EndMS, '.'),
			c.Text,
		)
	}
	return b.String()
}

// ClipSubtitleFileInPlace trims a subtitle file to [clipStartSec, clipEndSec] and
// shifts timestamps so 00:00:00,000 aligns with clipStartSec.
// On parse/format error or if 0 cues overlap the clip, the original misaligned file
// is removed so a clipped video is never left with full-video timestamps.
func ClipSubtitleFileInPlace(path string, clipStartSec, clipEndSec float64) (kept int, err error) {
	cues, err := ParseSubtitleFile(path)
	if err != nil {
		_ = os.Remove(path)
		return 0, err
	}
	clipped := ClipSubtitleCues(cues, clipStartSec, clipEndSec)
	if len(clipped) == 0 {
		_ = os.Remove(path)
		return 0, nil
	}
	var content string
	switch strings.ToLower(filepath.Ext(path)) {
	case ".srt":
		content = FormatSRT(clipped)
	case ".vtt":
		content = FormatVTT(clipped)
	default:
		_ = os.Remove(path)
		return 0, fmt.Errorf("暂不支持写回 %s 格式字幕", filepath.Ext(path))
	}
	if err := fsutil.WriteFileAtomic(path, []byte(content)); err != nil {
		_ = os.Remove(path)
		return 0, err
	}
	return len(clipped), nil
}

// ResolveClipWindow determines the actual [start, end] source timeline covered by
// the produced clip file. For fast (stream-copy) cuts whose container lacks edit-list
// trimming and snapped back to an earlier keyframe (making actual duration longer
// than requested), the start is shifted backward to match the real output timeline.
func ResolveClipWindow(ctx context.Context, mediaPath string, reqStart, reqEnd float64, precise bool) (actualStart, actualEnd float64) {
	actualDur := probeClipPlayableDuration(ctx, mediaPath)
	return resolveClipWindowFromDuration(reqStart, reqEnd, actualDur, precise)
}

func resolveClipWindowFromDuration(reqStart, reqEnd, actualDur float64, precise bool) (actualStart, actualEnd float64) {
	reqDur := reqEnd - reqStart
	if actualDur <= 0 || reqDur <= 0 {
		return reqStart, reqEnd
	}
	const tol = 0.15
	if !precise && actualDur > reqDur+tol {
		// Keyframe snap moved the cut start earlier while stopping near reqEnd.
		actualStart = math.Max(0, reqEnd-actualDur)
		return actualStart, actualStart + actualDur
	}
	if actualDur < reqDur-tol {
		// Source ended earlier than reqEnd.
		return reqStart, reqStart + actualDur
	}
	return reqStart, reqEnd
}

func probeClipPlayableDuration(ctx context.Context, mediaPath string) float64 {
	if mediaPath == "" {
		return 0
	}
	fp := FindBinary("ffprobe")
	if fp == "" {
		return 0
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := HideCmd(exec.CommandContext(pctx, fp,
		"-v", "error",
		"-show_entries", "format=duration:stream=codec_type,duration",
		"-of", "json",
		mediaPath,
	))
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			Duration  string `json:"duration"`
		} `json:"streams"`
	}
	if json.Unmarshal(out, &parsed) != nil {
		return 0
	}
	for _, st := range parsed.Streams {
		if st.CodecType == "video" {
			if d, ok := parseProgFloat(st.Duration); ok && d > 0 {
				return d
			}
		}
	}
	if d, ok := parseProgFloat(parsed.Format.Duration); ok && d > 0 {
		return d
	}
	return 0
}

// subtitleLangFromFilename extracts the language suffix from "<stem>.<lang>.srt".
func subtitleLangFromFilename(filePath string) string {
	base := filepath.Base(filePath)
	ext := filepath.Ext(base)
	noExt := strings.TrimSuffix(base, ext)
	if idx := strings.LastIndexByte(noExt, '.'); idx >= 0 && idx+1 < len(noExt) {
		cand := strings.TrimSpace(noExt[idx+1:])
		if len(cand) > 0 && len(cand) <= 16 && !strings.ContainsAny(cand, " /\\[]()") {
			return cand
		}
	}
	return ""
}

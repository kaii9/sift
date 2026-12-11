// Package fsutil 提供文件名清理、防重名、原子写文件等小工具。
package fsutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var reservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// SanitizeName 把文件名里 Windows/安卓不允许的字符替换掉。
func SanitizeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 32, strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimRight(strings.TrimSpace(b.String()), ". ")
	if s == "" {
		s = "download"
	}
	ext := filepath.Ext(s)
	base := strings.TrimSuffix(s, ext)
	if reservedNames[strings.ToUpper(base)] {
		base = "_" + base
	}
	// 限制长度（按字节，留出 “ (99).pandl” 的余量）
	const maxBytes = 200
	if len(base)+len(ext) > maxBytes {
		if len(ext) > 30 {
			ext = ""
		}
		for len(base)+len(ext) > maxBytes {
			_, size := utf8.DecodeLastRuneInString(base)
			base = base[:len(base)-size]
		}
	}
	return base + ext
}

// maxUniqueTries 是 UniquePath 最多试多少个名字（正常情况下几次就够了）。
const maxUniqueTries = 10000

// UniquePath 在 dir 里找一个不冲突的文件路径：“a.zip” 已存在就用 “a (1).zip”，以此类推。
// taken 用来排除其他任务已经占用的路径，可为 nil。
// 查文件时遇到“不存在 / 已存在”以外的错误（没有权限、磁盘出错……）直接返回错误：
// 换名字也解决不了，一直试下去会卡死调用方（调用方通常拿着队列锁）。
func UniquePath(dir, name string, taken func(string) bool) (string, error) {
	// 先确认保存位置是个能访问的文件夹：Windows 把「上一级其实是文件」报成「不存在」，
	// 不先查的话会拿到一个根本建不出来的路径
	if st, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("无法访问保存位置 %s：%w", dir, err)
	} else if !st.IsDir() {
		return "", fmt.Errorf("保存位置 %s 不是文件夹", dir)
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; i < maxUniqueTries; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		p := filepath.Join(dir, n)
		if taken != nil && taken(p) {
			continue
		}
		_, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
		if err != nil {
			return "", fmt.Errorf("无法访问保存位置 %s：%w", dir, err)
		}
	}
	return "", fmt.Errorf("%s 里同名文件太多，找不到可用的文件名", dir)
}

// WriteJSON 原子地把 v 写成 JSON 文件：先写临时文件再改名，写一半断电也不会损坏原文件。
func WriteJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data)
}

// WriteFileAtomic 原子写文件（默认权限 0644）。
func WriteFileAtomic(path string, data []byte) error {
	return WriteFileAtomicMode(path, data, 0o644)
}

// WriteFileAtomicMode 以指定权限原子写文件（敏感凭据请传 0o600）。
func WriteFileAtomicMode(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp, perm)
	return os.Rename(tmp, path)
}

// ReadJSON 读取 JSON 文件；文件不存在时返回 os.ErrNotExist。
func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// BuildPackageDirName 按「[来源-类型] 内容名称」生成跨平台安全的独立打包文件夹名。
// 限制总字节长度以兼容 Windows MAX_PATH 与 macOS 255 字节文件名上限。
func BuildPackageDirName(source, kindLabel, title string) string {
	src := strings.TrimSpace(source)
	if src == "" {
		src = "Sift"
	}
	src = sanitizeSegment(src, 24)

	kind := strings.TrimSpace(kindLabel)
	if kind == "" {
		kind = "文件"
	}
	kind = sanitizeSegment(kind, 18)

	rawTitle := strings.TrimSpace(title)
	// 若标题本身是单个带常见扩展名的文件名（如 Ubuntu.iso / clip.mp4），去掉扩展名让目录名更自然
	if ext := filepath.Ext(rawTitle); ext != "" && len(ext) <= 7 && len(rawTitle) > len(ext)+1 && !strings.ContainsAny(ext[1:], " \t") {
		rawTitle = strings.TrimSuffix(rawTitle, ext)
	}
	cleanTitle := sanitizeSegment(rawTitle, 90)
	if cleanTitle == "" {
		cleanTitle = "未命名内容"
	}

	prefix := fmt.Sprintf("[%s-%s] ", src, kind)
	name := prefix + cleanTitle
	return SanitizeName(name)
}

func sanitizeSegment(s string, maxBytes int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 32, strings.ContainsRune(`<>:"/\|?*[]`, r):
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	out = strings.TrimRight(out, ". ")
	if maxBytes > 0 && len(out) > maxBytes {
		for len(out) > maxBytes {
			_, sz := utf8.DecodeLastRuneInString(out)
			out = out[:len(out)-sz]
		}
		out = strings.TrimRight(strings.TrimSpace(out), ". ")
	}
	return out
}

// LooksLikePackageDir 判断目录名是否符合 Sift 打包文件夹命名「[来源-类型] 内容名称」。
func LooksLikePackageDir(dirPath string) bool {
	base := filepath.Base(filepath.Clean(dirPath))
	if !strings.HasPrefix(base, "[") {
		return false
	}
	closeIdx := strings.Index(base, "]")
	if closeIdx <= 2 {
		return false
	}
	tag := base[1:closeIdx]
	return strings.Contains(tag, "-") && len(strings.TrimSpace(base[closeIdx+1:])) > 0
}

// IsSafeDeletionTarget 防止误删根目录、用户主目录或下载总根目录。
func IsSafeDeletionTarget(target, downloadRoot string) bool {
	p := strings.TrimSpace(target)
	if p == "" {
		return false
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	abs = filepath.Clean(abs)
	if abs == "/" || abs == "." || filepath.Dir(abs) == abs {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homeAbs := filepath.Clean(home)
		if samePath(abs, homeAbs) {
			return false
		}
	}
	if strings.TrimSpace(downloadRoot) != "" {
		if rootAbs, err := filepath.Abs(downloadRoot); err == nil {
			if samePath(abs, filepath.Clean(rootAbs)) {
				return false
			}
		}
	}
	return true
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func isWithinDir(child, parent string) bool {
	c, err1 := filepath.Abs(child)
	p, err2 := filepath.Abs(parent)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(p), filepath.Clean(c))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// RemoveEmptyParentsUpTo 自底向上清理已被清空的目录（忽略 .DS_Store / Thumbs.db），
// 最多删到 stopDir（包含 stopDir 本身，前提是它已空且通过安全检查）。
func RemoveEmptyParentsUpTo(startDir, stopDir, downloadRoot string) {
	if strings.TrimSpace(startDir) == "" || strings.TrimSpace(stopDir) == "" {
		return
	}
	cur, err := filepath.Abs(startDir)
	if err != nil {
		return
	}
	stop, err := filepath.Abs(stopDir)
	if err != nil {
		return
	}
	cur = filepath.Clean(cur)
	stop = filepath.Clean(stop)
	for {
		if !samePath(cur, stop) && !isWithinDir(cur, stop) {
			break
		}
		if !IsSafeDeletionTarget(cur, downloadRoot) {
			break
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			break
		}
		onlyNoise := true
		for _, e := range entries {
			n := e.Name()
			if n != ".DS_Store" && !strings.EqualFold(n, "Thumbs.db") && !strings.EqualFold(n, "desktop.ini") {
				onlyNoise = false
				break
			}
		}
		if !onlyNoise {
			break
		}
		if err := os.RemoveAll(cur); err != nil {
			break
		}
		if samePath(cur, stop) {
			break
		}
		next := filepath.Dir(cur)
		if next == cur {
			break
		}
		cur = next
	}
}

// SafeDeleteDownload 删除已下载文件或专属打包文件夹。
// removeFn 可传入 TrashFile（macOS 移入废纸篓）或 os.RemoveAll。
// wholePackage 为 true 时（如单条视频/图文/BT 包），若 packageDir 合法且不是下载根目录，直接整包移除（含字幕/弹幕/封面附属文件）。
// wholePackage 为 false 时（如多文件网盘分享中的单个文件），仅删除 filePath 并清理变空的父级目录直至 packageDir。
func SafeDeleteDownload(filePath, packageDir, downloadRoot string, wholePackage bool, removeFn func(string) error) (bool, error) {
	if removeFn == nil {
		removeFn = os.RemoveAll
	}
	pkg := strings.TrimSpace(packageDir)
	fp := strings.TrimSpace(filePath)
	if pkg == "" && fp != "" {
		parent := filepath.Dir(fp)
		if LooksLikePackageDir(parent) && IsSafeDeletionTarget(parent, downloadRoot) {
			pkg = parent
		}
	}

	if wholePackage && pkg != "" && IsSafeDeletionTarget(pkg, downloadRoot) {
		if _, err := os.Lstat(pkg); err == nil {
			if err := removeFn(pkg); err != nil {
				return false, err
			}
			return true, nil
		}
	}

	if fp == "" || !IsSafeDeletionTarget(fp, downloadRoot) {
		return false, nil
	}
	if _, err := os.Lstat(fp); errors.Is(err, os.ErrNotExist) {
		// 文件已不在磁盘上；若专属打包目录变空也清理掉
		if pkg != "" {
			RemoveEmptyParentsUpTo(filepath.Dir(fp), pkg, downloadRoot)
		}
		return false, nil
	}
	if err := removeFn(fp); err != nil {
		return false, err
	}
	if pkg != "" {
		RemoveEmptyParentsUpTo(filepath.Dir(fp), pkg, downloadRoot)
	}
	return true, nil
}

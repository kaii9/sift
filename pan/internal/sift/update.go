package sift

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultUpdateRepo points to the official GitHub release repository and can be overridden via
// SIFT_UPDATE_REPO env var or settings.extra["update_repo"].
var DefaultUpdateRepo = firstNonEmpty(strings.TrimSpace(os.Getenv("SIFT_UPDATE_REPO")), "kaii9/sift")

var (
	reWinAsset   = regexp.MustCompile(`^(?:Sift|LinkDownloader)-(\d+(?:\.\d+)*)-windows(?:-(x64|x86_64|amd64|arm64|aarch64))?(?:-setup\.exe|\.zip)$`)
	reMacAsset   = regexp.MustCompile(`^(?:Sift|LinkDownloader)-(\d+(?:\.\d+)*)-macos(?:-(arm64|aarch64|x86_64|amd64|x64|universal))?\.(?:dmg|zip)$`)
	reLinuxAsset = regexp.MustCompile(`^(?:Sift|LinkDownloader)-(\d+(?:\.\d+)*)-linux-(x86_64|amd64|x64|arm64|aarch64)(?:-headless\.tar\.gz|\.(?:AppImage|deb))$`)
	reDigits     = regexp.MustCompile(`\d+`)
	reBullet     = regexp.MustCompile(`^(?:[-*+•]|\d+[.、])\s+(.*)$`)
	rePlatTag    = regexp.MustCompile(`^[\[【(（]\s*([^\]】)）]{1,12})\s*[\]】)）]\s*[:：]?\s*(.*)$`)
)

type ReleaseSection struct {
	Title string   `json:"title"`
	Items []string `json:"items"`
}

type ReleaseInfo struct {
	Version   string           `json:"version"`
	Page      string           `json:"page"`
	Download  string           `json:"download"`
	Notes     string           `json:"notes"`
	Sections  []ReleaseSection `json:"sections"`
	Published string           `json:"published"`
	Size      int64            `json:"size"`
	Digest    string           `json:"digest"`
	Name      string           `json:"name"`
}

type UpdateCheckResult struct {
	Configured bool         `json:"configured"`
	Repo       string       `json:"repo"`
	Current    string       `json:"current"`
	Release    *ReleaseInfo `json:"release"`
}

type ghRelease struct {
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Body        string `json:"body"`
	Assets      []struct {
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		DownloadURL string `json:"browser_download_url"`
		Digest      string `json:"digest"`
	} `json:"assets"`
}

func compareVersions(a, b string) int {
	pa := reDigits.FindAllString(a, -1)
	pb := reDigits.FindAllString(b, -1)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func normalizeReleaseArch(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "amd64", "x64", "x86_64":
		return "x86_64"
	case "arm64", "aarch64":
		return "arm64"
	case "universal":
		return "universal"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func assetRank(platform, name, assetArch, wantArch string) int {
	want := normalizeReleaseArch(wantArch)
	got := normalizeReleaseArch(assetArch)

	switch platform {
	case "windows":
		isSetup := 0
		if strings.HasSuffix(name, "-setup.exe") {
			isSetup = 2
		}
		if got == "" {
			// Legacy un-arched naming (e.g. Sift-2.7.0-windows-setup.exe / .zip)
			return 1 + isSetup
		}
		if got == want {
			return 10 + isSetup
		}
		return -1

	case "linux":
		if got != want {
			return -1
		}
		switch {
		case strings.HasSuffix(name, ".AppImage"):
			return 30
		case strings.HasSuffix(name, ".deb"):
			return 20
		case strings.HasSuffix(name, "-headless.tar.gz"):
			return 5
		default:
			return -1
		}

	default: // macos
		isDmg := 0
		if strings.HasSuffix(name, ".dmg") {
			isDmg = 10
		}
		if got == want {
			return isDmg + 3
		}
		if got == "universal" || got == "" {
			return isDmg + 2
		}
		return -1
	}
}

func ParseRelease(raw []byte, platform, current, arch string) *ReleaseInfo {
	var data ghRelease
	if json.Unmarshal(raw, &data) != nil {
		return nil
	}
	var rx *regexp.Regexp
	switch platform {
	case "macos":
		rx = reMacAsset
	case "linux":
		rx = reLinuxAsset
	default:
		platform = "windows"
		rx = reWinAsset
	}
	if arch == "" {
		arch = runtime.GOARCH
	}
	arch = normalizeReleaseArch(arch)
	var bestVer string
	bestRank := -1
	bestIdx := -1
	for i, a := range data.Assets {
		m := rx.FindStringSubmatch(a.Name)
		if len(m) < 3 {
			continue
		}
		rank := assetRank(platform, a.Name, m[2], arch)
		if rank < 0 {
			continue
		}
		v := m[1]
		if bestVer == "" || compareVersions(v, bestVer) > 0 || (v == bestVer && rank > bestRank) {
			bestVer, bestRank, bestIdx = v, rank, i
		}
	}
	if bestIdx < 0 || compareVersions(bestVer, current) <= 0 {
		return nil
	}
	a := data.Assets[bestIdx]
	digest := ""
	if strings.HasPrefix(a.Digest, "sha256:") {
		digest = strings.ToLower(a.Digest[7:])
	}
	notes := data.Body
	if len(notes) > 4000 {
		notes = notes[:4000]
	}
	return &ReleaseInfo{
		Version:   bestVer,
		Page:      data.HTMLURL,
		Download:  a.DownloadURL,
		Notes:     notes,
		Sections:  parseReleaseNotes(data.Body, platform),
		Published: data.PublishedAt,
		Size:      a.Size,
		Digest:    digest,
		Name:      a.Name,
	}
}

func parseReleaseNotes(body, platform string) []ReleaseSection {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	tagGroups := map[string]map[string]bool{
		"macos":   {"macos": true, "mac": true, "osx": true},
		"windows": {"windows": true, "win": true, "pc": true},
		"linux":   {"linux": true, "ubuntu": true, "debian": true, "appimage": true, "headless": true},
	}
	mine := tagGroups[platform]
	if mine == nil {
		mine = tagGroups["windows"]
	}
	other := map[string]bool{}
	for k, grp := range tagGroups {
		if k == platform {
			continue
		}
		for tag := range grp {
			other[tag] = true
		}
	}
	var sections []ReleaseSection
	var cur *ReleaseSection
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "### ") {
			title := strings.TrimSpace(strings.TrimPrefix(line, "### "))
			sections = append(sections, ReleaseSection{Title: title})
			cur = &sections[len(sections)-1]
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		m := reBullet.FindStringSubmatch(line)
		if len(m) < 2 {
			continue
		}
		item := strings.TrimSpace(m[1])
		if tm := rePlatTag.FindStringSubmatch(item); len(tm) == 3 {
			tag := strings.ToLower(strings.TrimSpace(tm[1]))
			if other[tag] {
				continue
			}
			if mine[tag] {
				item = strings.TrimSpace(tm[2])
			}
		}
		if item == "" {
			continue
		}
		if cur == nil {
			sections = append(sections, ReleaseSection{})
			cur = &sections[len(sections)-1]
		}
		cur.Items = append(cur.Items, item)
	}
	return sections
}

func CheckOfficialUpdate(ctx context.Context, repo, current, proxyStr string) (UpdateCheckResult, error) {
	target := strings.TrimSpace(repo)
	if target == "" {
		target = DefaultUpdateRepo
	}
	if target == "" {
		return UpdateCheckResult{Configured: false, Current: current}, nil
	}
	plat := "windows"
	switch runtime.GOOS {
	case "darwin":
		plat = "macos"
	case "linux":
		plat = "linux"
	}
	client := NewHTTPClient(proxyStr, 12*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/repos/"+target+"/releases/latest", nil)
	if err != nil {
		return UpdateCheckResult{Configured: true, Repo: target, Current: current}, err
	}
	req.Header.Set("User-Agent", "Sift-update-check")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return UpdateCheckResult{Configured: true, Repo: target, Current: current}, err
	}
	defer resp.Body.Close()
	var buf []byte
	buf, err = readAllLimit(resp.Body, 2<<20)
	if err != nil {
		return UpdateCheckResult{Configured: true, Repo: target, Current: current}, err
	}
	rel := ParseRelease(buf, plat, current, "")
	if rel != nil && rel.Page == "" {
		rel.Page = "https://github.com/" + target + "/releases/latest"
	}
	return UpdateCheckResult{
		Configured: true,
		Repo:       target,
		Current:    current,
		Release:    rel,
	}, nil
}

func readAllLimit(r interface{ Read([]byte) (int, error) }, max int64) ([]byte, error) {
	var out []byte
	buf := make([]byte, 32*1024)
	for int64(len(out)) < max {
		n, err := r.Read(buf)
		if n > 0 {
			out = append(out, buf[:n]...)
		}
		if err != nil {
			if err.Error() == "EOF" {
				return out, nil
			}
			return out, err
		}
	}
	return out, nil
}

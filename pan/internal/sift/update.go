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
	reWinAsset = regexp.MustCompile(`^(?:Sift|LinkDownloader)-(\d+(?:\.\d+)*)-windows(?:-setup\.exe|\.zip)$`)
	reMacAsset = regexp.MustCompile(`^(?:Sift|LinkDownloader)-(\d+(?:\.\d+)*)-macos(?:-(arm64|x86_64|universal))?\.(?:dmg|zip)$`)
	reDigits   = regexp.MustCompile(`\d+`)
	reBullet   = regexp.MustCompile(`^(?:[-*+•]|\d+[.、])\s+(.*)$`)
	rePlatTag  = regexp.MustCompile(`^[\[【(（]\s*([^\]】)）]{1,12})\s*[\]】)）]\s*[:：]?\s*(.*)$`)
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

func assetRank(platform, name, arch string) int {
	if platform == "windows" {
		if strings.HasSuffix(name, "-setup.exe") {
			return 2
		}
		return 1
	}
	isDmg := 0
	if strings.HasSuffix(name, ".dmg") {
		isDmg = 10
	}
	if strings.Contains(name, "-"+arch+".") {
		return isDmg + 3
	}
	if strings.Contains(name, "-universal.") || strings.HasSuffix(name, "-macos.dmg") || strings.HasSuffix(name, "-macos.zip") {
		return isDmg + 2
	}
	return -1
}

func ParseRelease(raw []byte, platform, current, arch string) *ReleaseInfo {
	var data ghRelease
	if json.Unmarshal(raw, &data) != nil {
		return nil
	}
	rx := reWinAsset
	if platform == "macos" {
		rx = reMacAsset
	}
	if arch == "" {
		arch = runtime.GOARCH
		if arch == "amd64" {
			arch = "x86_64"
		}
	}
	var bestVer string
	bestRank := -1
	bestIdx := -1
	for i, a := range data.Assets {
		m := rx.FindStringSubmatch(a.Name)
		if len(m) < 2 {
			continue
		}
		rank := assetRank(platform, a.Name, arch)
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
	mine := map[string]bool{"macOS": true, "Mac": true, "OSX": true}
	other := map[string]bool{"Windows": true, "Win": true, "PC": true}
	if platform == "windows" {
		mine, other = other, mine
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
			tag := strings.TrimSpace(tm[1])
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
	if runtime.GOOS == "darwin" {
		plat = "macos"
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

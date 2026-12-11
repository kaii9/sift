package sift

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// NetscapeCookie represents a single browser/site cookie stored encrypted on disk.
type NetscapeCookie struct {
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Secure   bool   `json:"secure"`
	Expires  int64  `json:"expires"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	HTTPOnly bool   `json:"httpOnly,omitempty"`
}

func DumpNetscapeCookies(cookies []NetscapeCookie) string {
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n")
	for _, c := range cookies {
		if c.Name == "" || c.Domain == "" {
			continue
		}
		dom := c.Domain
		includeSub := "FALSE"
		if strings.HasPrefix(dom, ".") {
			includeSub = "TRUE"
		}
		p := c.Path
		if p == "" {
			p = "/"
		}
		sec := "FALSE"
		if c.Secure {
			sec = "TRUE"
		}
		exp := c.Expires
		if exp < 0 {
			exp = 0
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", dom, includeSub, p, sec, exp, c.Name, c.Value)
	}
	return b.String()
}

func ParseNetscapeCookies(text string) []NetscapeCookie {
	var out []NetscapeCookie
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 7 {
			continue
		}
		exp, _ := strconv.ParseInt(strings.TrimSpace(parts[4]), 10, 64)
		out = append(out, NetscapeCookie{
			Domain:  strings.TrimSpace(parts[0]),
			Path:    strings.TrimSpace(parts[2]),
			Secure:  strings.EqualFold(strings.TrimSpace(parts[3]), "TRUE"),
			Expires: exp,
			Name:    strings.TrimSpace(parts[5]),
			Value:   strings.TrimSpace(parts[6]),
		})
	}
	return out
}

func ToHTTPCookies(cookies []NetscapeCookie) []*http.Cookie {
	out := make([]*http.Cookie, 0, len(cookies))
	for _, c := range cookies {
		out = append(out, &http.Cookie{
			Name:   c.Name,
			Value:  c.Value,
			Domain: c.Domain,
			Path:   firstNonEmpty(c.Path, "/"),
			Secure: c.Secure,
		})
	}
	return out
}

// LoadAllCookies decrypts and merges all stored cookies from DATA/cookies/*.bin with extraCookies.
func LoadAllCookies(secrets *SecretStore, dataDir string, extraCookies []NetscapeCookie) []NetscapeCookie {
	cookieDir := filepath.Join(dataDir, "cookies")
	var all []NetscapeCookie
	if secrets != nil {
		if entries, err := os.ReadDir(cookieDir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".bin") {
					continue
				}
				raw, err := secrets.ReadFile(filepath.Join(cookieDir, e.Name()))
				if err != nil {
					continue
				}
				all = append(all, ParseNetscapeCookies(string(raw))...)
			}
		}
	}
	all = append(all, extraCookies...)
	return all
}

// WriteMergedCookieTemp writes all encrypted cookies from DATA/cookies/*.bin into a 0600 temp file
// for yt-dlp to read, returning the temp path and a cleanup function.
func WriteMergedCookieTemp(secrets *SecretStore, dataDir string, extraCookies []NetscapeCookie) (string, func()) {
	all := LoadAllCookies(secrets, dataDir, extraCookies)
	if len(all) == 0 {
		return "", func() {}
	}
	f, err := os.CreateTemp("", "sift-ck-*.txt")
	if err != nil {
		return "", func() {}
	}
	p := f.Name()
	_ = os.Chmod(p, 0o600)
	_, _ = f.WriteString(DumpNetscapeCookies(all))
	_ = f.Close()
	return p, func() { _ = os.Remove(p) }
}

func CookieHeaderForURL(cookies []NetscapeCookie, rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	var pairs []string
	for _, c := range cookies {
		dom := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
		if dom != "" && (host == dom || strings.HasSuffix(host, "."+dom)) {
			pairs = append(pairs, c.Name+"="+c.Value)
		}
	}
	return strings.Join(pairs, "; ")
}

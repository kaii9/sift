package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"pandl/internal/sift"
)

const (
	sessionCookieName  = "sift_session"
	sessionTTL         = 90 * 24 * time.Hour
	maxRevokedNonces   = 256
	maxAuthFailsPerMin = 10
	maxRPCBodyBytes    = 4 << 20 // 4 MiB
)

var (
	_, tailscaleIPv4Net, _ = net.ParseCIDR("100.64.0.0/10")
	_, tailscaleIPv6Net, _ = net.ParseCIDR("fd7a:115c:a1e0::/48")
)

// remoteBlockedMethods are host-local GUI/admin RPCs that remote browsers may never invoke.
var remoteBlockedMethods = map[string]bool{
	"openPath":                 true,
	"revealPath":               true,
	"openUrl":                  true,
	"shutdown":                 true,
	"cookieBrowserLogin":       true,
	"biliBrowserLogin":         true,
	"remoteStatus":             true,
	"remoteConfigure":          true,
	"remoteRotateToken":        true,
	"remoteRestartTunnel":      true,
	"remoteInstallCloudflared": true,
	"botStatus":                true,
	"botConfigure":             true,
	"botTest":                  true,
}

// ---------------------------------------------------------------- Event Hub (stdout + SSE fan-out)

type sseFrame struct {
	Channel string `json:"channel"`
	Event   string `json:"event"`
	Data    any    `json:"data,omitempty"`
}

type eventHub struct {
	out      *writer
	headless bool

	mu      sync.RWMutex
	subs    map[chan []byte]struct{}
	hooks   map[int]func(event)
	hookSeq int
}

func newEventHub(out *writer, headless bool) *eventHub {
	return &eventHub{
		out:      out,
		headless: headless,
		subs:     map[chan []byte]struct{}{},
		hooks:    map[int]func(event){},
	}
}

func eventChannel(ev string) string {
	switch ev {
	case "tasks", "progress", "addProgress", "listProgress", "tgScanProgress", "captcha":
		return "pan"
	case "ready", "fatal", "exited":
		return "both"
	default:
		return "media"
	}
}

func (h *eventHub) emit(ev event) {
	if !h.headless && h.out != nil {
		h.out.send(ev)
	}
	h.mu.RLock()
	hasSubs := len(h.subs) > 0
	var hooks []func(event)
	if len(h.hooks) > 0 {
		hooks = make([]func(event), 0, len(h.hooks))
		for _, fn := range h.hooks {
			hooks = append(hooks, fn)
		}
	}
	h.mu.RUnlock()
	for _, fn := range hooks {
		fn(ev)
	}
	if !hasSubs {
		return
	}
	b, err := json.Marshal(sseFrame{
		Channel: eventChannel(ev.Event),
		Event:   ev.Event,
		Data:    ev.Data,
	})
	if err != nil {
		return
	}
	h.mu.RLock()
	for ch := range h.subs {
		select {
		case ch <- b:
		default:
			// Drop for slow/backgrounded mobile client rather than blocking desktop engine.
		}
	}
	h.mu.RUnlock()
}

func (h *eventHub) subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 64)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *eventHub) addHook(fn func(event)) func() {
	h.mu.Lock()
	h.hookSeq++
	id := h.hookSeq
	h.hooks[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.hooks, id)
		h.mu.Unlock()
	}
}

func (h *eventHub) closeAll() {
	h.mu.Lock()
	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}
	h.hooks = map[int]func(event){}
	h.mu.Unlock()
}

// ---------------------------------------------------------------- Remote Web / Mobile PWA Server

type RemoteStatus struct {
	Running          bool     `json:"running"`
	Enabled          bool     `json:"enabled"`
	Bind             string   `json:"bind"`
	Port             int      `json:"port"`
	TrustTailscale   bool     `json:"trustTailscale"`
	ListenAddr       string   `json:"listenAddr"`
	LoopbackAddr     string   `json:"loopbackAddr,omitempty"`
	URLs             []string `json:"urls"`
	PairURLs         []string `json:"pairUrls"`
	QRDataURL        string   `json:"qrDataUrl,omitempty"`
	Token            string   `json:"token,omitempty"`
	TailscaleIP      string   `json:"tailscaleIp,omitempty"`
	LANIPs           []string `json:"lanIps"`
	TailscaleMissing bool     `json:"tailscaleMissing"`
	TunnelURL        string   `json:"tunnelUrl,omitempty"`
	TunnelState      string   `json:"tunnelState,omitempty"`
	TunnelError      string   `json:"tunnelError,omitempty"`
	CloudflaredFound bool     `json:"cloudflaredFound"`
	CloudflaredPath  string   `json:"cloudflaredPath,omitempty"`
	WebDirReady      bool     `json:"webDirReady"`
	WebDir           string   `json:"webDir,omitempty"`
	Error            string   `json:"error,omitempty"`
}

type remoteServer struct {
	srv         *server
	hub         *eventHub
	tokenFile   string
	fixedToken  string
	fixedAddr   string
	webDirOpt   string
	readyDataFn func() map[string]any
	tunnel      *cfTunnel

	mu             sync.Mutex
	httpSrv        *http.Server
	listener       net.Listener
	loopbackSrv    *http.Server
	loopbackLn     net.Listener
	running        bool
	listenAdr      string
	loopbackAdr    string
	bindMode       string
	port           int
	trustTailscale bool
	lastErr        string
	token          string
	revokedNonces  map[string]time.Time
	failHits       map[string][]time.Time
	sseStop        chan struct{}
}

func newRemoteServer(srv *server, hub *eventHub, fixedAddr, webDir, fixedToken string, readyDataFn func() map[string]any) *remoteServer {
	return &remoteServer{
		srv:           srv,
		hub:           hub,
		tokenFile:     filepath.Join(srv.dataDir, "remote_token.enc"),
		fixedToken:    strings.TrimSpace(fixedToken),
		fixedAddr:     strings.TrimSpace(fixedAddr),
		webDirOpt:     strings.TrimSpace(webDir),
		readyDataFn:   readyDataFn,
		tunnel:        newCFTunnel(),
		revokedNonces: map[string]time.Time{},
		failHits:      map[string][]time.Time{},
	}
}

func generateRandomToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (rs *remoteServer) ensureTokenLocked() (string, error) {
	if rs.fixedToken != "" {
		rs.token = rs.fixedToken
		return rs.token, nil
	}
	if rs.token != "" {
		return rs.token, nil
	}
	if raw, err := rs.srv.secrets.ReadFile(rs.tokenFile); err == nil {
		if tok := strings.TrimSpace(string(raw)); len(tok) >= 16 {
			rs.token = tok
			return tok, nil
		}
	}
	tok, err := generateRandomToken(24)
	if err != nil {
		return "", err
	}
	if err := rs.srv.secrets.WriteFile(rs.tokenFile, []byte(tok)); err != nil {
		return "", err
	}
	rs.token = tok
	return tok, nil
}

func (rs *remoteServer) RotateToken() (RemoteStatus, error) {
	rs.mu.Lock()
	if rs.fixedToken != "" {
		rs.mu.Unlock()
		return rs.Status(), errors.New("当前令牌由命令行或环境变量固定，无法在界面中重置")
	}
	tok, err := generateRandomToken(24)
	if err != nil {
		rs.mu.Unlock()
		return rs.Status(), err
	}
	if err := rs.srv.secrets.WriteFile(rs.tokenFile, []byte(tok)); err != nil {
		rs.mu.Unlock()
		return rs.Status(), err
	}
	rs.token = tok
	// Rotating rs.token immediately invalidates all HMAC-signed sessions.
	rs.revokedNonces = map[string]time.Time{}
	if rs.sseStop != nil {
		close(rs.sseStop)
		rs.sseStop = make(chan struct{})
	}
	rs.mu.Unlock()
	return rs.Status(), nil
}

func (rs *remoteServer) StartFromCLI() error {
	if rs.fixedAddr == "" {
		return nil
	}
	return rs.startOnAddr(rs.fixedAddr, "cli", 0)
}

func (rs *remoteServer) effectiveProxy(s sift.Settings) string {
	if p := strings.TrimSpace(s.Proxy); p != "" {
		return p
	}
	return sift.SystemProxy()
}

func (rs *remoteServer) emitRemoteStatus() {
	if rs.hub != nil {
		rs.hub.emit(event{Event: "remoteStatus", Data: rs.Status()})
	}
}

func (rs *remoteServer) ApplySettings(s sift.Settings) RemoteStatus {
	if rs.fixedAddr != "" {
		return rs.Status()
	}
	rs.mu.Lock()
	wasTrusted := rs.trustTailscale
	rs.trustTailscale = s.RemoteTrustTailscale
	// If Tailscale trust was revoked while running, bounce live SSE streams so clients re-authenticate.
	if wasTrusted && !s.RemoteTrustTailscale && rs.sseStop != nil {
		close(rs.sseStop)
		rs.sseStop = make(chan struct{})
	}
	rs.mu.Unlock()
	if !s.RemoteEnabled {
		rs.Stop()
		return rs.Status()
	}
	addr := rs.resolveBindAddr(s.RemoteBind, s.RemotePort)
	if err := rs.startOnAddr(addr, s.RemoteBind, s.RemotePort); err != nil {
		rs.tunnel.stop()
		return rs.Status()
	}
	if s.RemoteBind == "cloudflare" {
		rs.mu.Lock()
		listenAddr := rs.listenAdr
		rs.mu.Unlock()
		if listenAddr != "" {
			bin := findCloudflared(rs.srv.dataDir)
			rs.tunnel.ensureRunning(bin, "http://"+listenAddr, rs.effectiveProxy(s), false, rs.emitRemoteStatus)
		}
	} else {
		rs.tunnel.stop()
	}
	return rs.Status()
}

func (rs *remoteServer) RestartTunnel() RemoteStatus {
	cur := rs.srv.settings.Get()
	if !cur.RemoteEnabled || cur.RemoteBind != "cloudflare" {
		return rs.Status()
	}
	rs.mu.Lock()
	listenAddr := rs.listenAdr
	rs.mu.Unlock()
	if listenAddr == "" {
		return rs.ApplySettings(cur)
	}
	bin := findCloudflared(rs.srv.dataDir)
	rs.tunnel.ensureRunning(bin, "http://"+listenAddr, rs.effectiveProxy(cur), true, rs.emitRemoteStatus)
	return rs.Status()
}

func (rs *remoteServer) InstallCloudflared(ctx context.Context) (RemoteStatus, error) {
	cur := rs.srv.settings.Get()
	if _, err := installCloudflared(ctx, rs.srv.dataDir, rs.effectiveProxy(cur)); err != nil {
		return rs.Status(), err
	}
	if cur.RemoteEnabled && cur.RemoteBind == "cloudflare" {
		return rs.ApplySettings(cur), nil
	}
	return rs.Status(), nil
}

func (rs *remoteServer) resolveBindAddr(bindMode string, port int) string {
	if port < 1024 || port > 65535 {
		port = 8787
	}
	switch bindMode {
	case "lan":
		return fmt.Sprintf("0.0.0.0:%d", port)
	case "localhost", "cloudflare":
		return fmt.Sprintf("127.0.0.1:%d", port)
	default: // "tailscale" (security-first: never silently widen to 0.0.0.0)
		tsIP, _ := detectNetworkIPs()
		if tsIP != "" {
			return net.JoinHostPort(tsIP, strconv.Itoa(port))
		}
		return fmt.Sprintf("127.0.0.1:%d", port)
	}
}

func needCompanionLoopback(addr, bindMode string) bool {
	if bindMode != "tailscale" {
		return false
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" || host == "0.0.0.0" || host == "::" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return false
	}
	return true
}

func primaryLoopbackAddr(listenAddr string, port int) string {
	host, portStr, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return ""
	}
	if portStr == "" && port > 0 {
		portStr = strconv.Itoa(port)
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" || host == "0.0.0.0" || host == "::" {
		if portStr != "" {
			return net.JoinHostPort("127.0.0.1", portStr)
		}
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return listenAddr
	}
	return ""
}

func (rs *remoteServer) startOnAddr(addr, bindMode string, port int) error {
	return rs.startOnAddrWithCompanion(addr, bindMode, port, "")
}

func (rs *remoteServer) startOnAddrWithCompanion(addr, bindMode string, port int, explicitCompanionAddr string) error {
	rs.mu.Lock()
	if rs.running && rs.listenAdr == addr && rs.bindMode == bindMode && explicitCompanionAddr == "" {
		if port > 0 {
			rs.port = port
		}
		rs.mu.Unlock()
		return nil
	}
	oldSrv, oldLoopbackSrv := rs.detachLocked()
	rs.mu.Unlock()
	shutdownHTTPServer(oldSrv)
	shutdownHTTPServer(oldLoopbackSrv)

	rs.mu.Lock()
	if _, err := rs.ensureTokenLocked(); err != nil {
		rs.lastErr = "生成访问令牌失败：" + err.Error()
		rs.mu.Unlock()
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		rs.lastErr = "无法监听 " + addr + "：" + err.Error()
		rs.mu.Unlock()
		return err
	}
	actualAddr := ln.Addr().String()
	actualPort := port
	if _, pStr, perr := net.SplitHostPort(actualAddr); perr == nil {
		if p, cerr := strconv.Atoi(pStr); cerr == nil {
			actualPort = p
		}
	}
	handler := rs.routes()
	sseStop := make(chan struct{})
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	loopbackAdr := primaryLoopbackAddr(actualAddr, actualPort)
	var loopbackLn net.Listener
	var loopbackSrv *http.Server
	companionTarget := strings.TrimSpace(explicitCompanionAddr)
	if companionTarget == "" && needCompanionLoopback(actualAddr, bindMode) && actualPort > 0 {
		companionTarget = fmt.Sprintf("127.0.0.1:%d", actualPort)
	}
	if companionTarget != "" {
		if cln, cerr := net.Listen("tcp", companionTarget); cerr == nil {
			loopbackLn = cln
			loopbackAdr = cln.Addr().String()
			loopbackSrv = &http.Server{
				Handler:           handler,
				ReadHeaderTimeout: 10 * time.Second,
				IdleTimeout:       120 * time.Second,
			}
		} else {
			log.Printf("[remote] companion loopback listener %s unavailable (Tailscale listener remains active): %v", companionTarget, cerr)
		}
	}

	rs.listener = ln
	rs.httpSrv = httpSrv
	rs.loopbackLn = loopbackLn
	rs.loopbackSrv = loopbackSrv
	rs.running = true
	rs.listenAdr = actualAddr
	rs.loopbackAdr = loopbackAdr
	rs.bindMode = bindMode
	rs.port = actualPort
	rs.lastErr = ""
	rs.sseStop = sseStop
	rs.mu.Unlock()

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[remote] http serve error: %v", err)
			rs.mu.Lock()
			if rs.httpSrv == httpSrv {
				rs.running = false
				rs.lastErr = err.Error()
			}
			rs.mu.Unlock()
		}
	}()
	if loopbackSrv != nil && loopbackLn != nil {
		go func() {
			if err := loopbackSrv.Serve(loopbackLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("[remote] companion loopback serve error: %v", err)
				rs.mu.Lock()
				if rs.loopbackSrv == loopbackSrv {
					rs.loopbackSrv = nil
					rs.loopbackLn = nil
					rs.loopbackAdr = ""
				}
				rs.mu.Unlock()
			}
		}()
	}
	return nil
}

func (rs *remoteServer) Stop() {
	rs.tunnel.stop()
	rs.mu.Lock()
	oldSrv, oldLoopbackSrv := rs.detachLocked()
	rs.mu.Unlock()
	shutdownHTTPServer(oldSrv)
	shutdownHTTPServer(oldLoopbackSrv)
}

func (rs *remoteServer) detachLocked() (*http.Server, *http.Server) {
	if rs.sseStop != nil {
		close(rs.sseStop)
		rs.sseStop = nil
	}
	srv := rs.httpSrv
	loopSrv := rs.loopbackSrv
	rs.httpSrv = nil
	rs.listener = nil
	rs.loopbackSrv = nil
	rs.loopbackLn = nil
	rs.running = false
	rs.listenAdr = ""
	rs.loopbackAdr = ""
	rs.lastErr = ""
	return srv, loopSrv
}

func shutdownHTTPServer(srv *http.Server) {
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func (rs *remoteServer) Status() RemoteStatus {
	cur := rs.srv.settings.Get()
	tsIP, lanIPs := detectNetworkIPs()
	webDir := rs.findWebDir()

	rs.mu.Lock()
	running := rs.running
	listenAddr := rs.listenAdr
	loopbackAddr := rs.loopbackAdr
	bindMode := cur.RemoteBind
	port := cur.RemotePort
	if rs.fixedAddr != "" {
		bindMode = "cli"
		if rs.port > 0 {
			port = rs.port
		}
	}
	lastErr := rs.lastErr
	tok := rs.token
	if tok == "" && (cur.RemoteEnabled || rs.fixedAddr != "") {
		tok, _ = rs.ensureTokenLocked()
	}
	rs.mu.Unlock()

	cfPath := findCloudflared(rs.srv.dataDir)
	tunnelURL, tunnelState, tunnelErr := rs.tunnel.snapshot()
	if bindMode != "cloudflare" {
		tunnelURL, tunnelState, tunnelErr = "", "", ""
	} else if !running {
		tunnelURL, tunnelState, tunnelErr = "", "", ""
		if cfPath == "" {
			tunnelState = "missing"
		}
	}

	urls := buildAccessURLs(running, listenAddr, bindMode, port, tsIP, lanIPs)
	tunnelReady := bindMode == "cloudflare" && tunnelState == "running" && tunnelURL != ""
	if tunnelReady {
		urls = append([]string{tunnelURL}, urls...)
	}
	pairURLs := make([]string, 0, len(urls))
	for _, u := range urls {
		if tok != "" {
			pairURLs = append(pairURLs, u+"/#pair="+url.QueryEscape(tok))
		}
	}
	trustTS := cur.RemoteTrustTailscale && rs.fixedAddr == ""
	qrData := ""
	if running && len(urls) > 0 && (bindMode != "cloudflare" || tunnelReady) {
		qrTarget := urls[0]
		if !(trustTS && bindMode == "tailscale" && tsIP != "") && len(pairURLs) > 0 {
			qrTarget = pairURLs[0]
		}
		if png, err := qrcode.Encode(qrTarget, qrcode.Medium, 220); err == nil {
			qrData = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
	}
	if lanIPs == nil {
		lanIPs = []string{}
	}
	return RemoteStatus{
		Running:          running,
		Enabled:          cur.RemoteEnabled || rs.fixedAddr != "",
		Bind:             bindMode,
		Port:             port,
		TrustTailscale:   trustTS,
		ListenAddr:       listenAddr,
		LoopbackAddr:     loopbackAddr,
		URLs:             urls,
		PairURLs:         pairURLs,
		QRDataURL:        qrData,
		Token:            tok,
		TailscaleIP:      tsIP,
		LANIPs:           lanIPs,
		TailscaleMissing: bindMode == "tailscale" && tsIP == "",
		TunnelURL:        tunnelURL,
		TunnelState:      tunnelState,
		TunnelError:      tunnelErr,
		CloudflaredFound: cfPath != "",
		CloudflaredPath:  cfPath,
		WebDirReady:      webDir != "",
		WebDir:           webDir,
		Error:            lastErr,
	}
}

func buildAccessURLs(running bool, listenAddr, bindMode string, port int, tsIP string, lanIPs []string) []string {
	if !running || listenAddr == "" {
		return []string{}
	}
	host, portStr, err := net.SplitHostPort(listenAddr)
	if err != nil {
		portStr = strconv.Itoa(port)
	}
	seen := map[string]bool{}
	var out []string
	add := func(h string) {
		if h == "" || seen[h] {
			return
		}
		seen[h] = true
		out = append(out, fmt.Sprintf("http://%s:%s", h, portStr))
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		if tsIP != "" {
			add(tsIP)
		}
		for _, ip := range lanIPs {
			add(ip)
		}
		add("127.0.0.1")
	} else {
		add(host)
	}
	return out
}

// detectNetworkIPs finds a Tailscale IPv4 (100.64.0.0/10 CGNAT) and private LAN IPv4 addresses.
func detectNetworkIPs() (tailscaleIP string, lanIPs []string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", nil
	}
	_, tsNet, _ := net.ParseCIDR("100.64.0.0/10")
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			if tsNet != nil && tsNet.Contains(ip4) {
				if tailscaleIP == "" {
					tailscaleIP = ip4.String()
				}
				continue
			}
			if ip4.IsPrivate() {
				lanIPs = append(lanIPs, ip4.String())
			}
		}
	}
	sort.Strings(lanIPs)
	return tailscaleIP, lanIPs
}

func (rs *remoteServer) findWebDir() string {
	candidates := []string{}
	if rs.webDirOpt != "" {
		candidates = append(candidates, rs.webDirOpt)
	}
	if env := strings.TrimSpace(os.Getenv("SIFT_WEB_DIR")); env != "" {
		candidates = append(candidates, env)
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err2 := filepath.EvalSymlinks(exe); err2 == nil {
			exe = resolved
		}
		exeDir := filepath.Dir(exe)
		parent := filepath.Dir(exeDir)
		repo := filepath.Dir(parent)
		candidates = append(candidates,
			filepath.Join(exeDir, "web"),
			filepath.Join(parent, "Resources", "web"),
			filepath.Join(repo, "desktop", "dist"),
		)
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(cwd, "desktop", "dist"),
			filepath.Join(filepath.Dir(cwd), "desktop", "dist"),
		)
	}
	for _, dir := range candidates {
		if st, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && !st.IsDir() {
			return dir
		}
	}
	return ""
}

// ---------------------------------------------------------------- HTTP Routing & Security Middleware

func (rs *remoteServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/status", rs.handleAuthStatus)
	mux.HandleFunc("/api/auth/login", rs.handleAuthLogin)
	mux.HandleFunc("/api/auth/logout", rs.handleAuthLogout)
	mux.HandleFunc("/api/rpc", rs.handleRPC)
	mux.HandleFunc("/api/events", rs.handleSSE)
	mux.HandleFunc("/api/files/", rs.handleFiles)
	mux.HandleFunc("/", rs.handleStatic)
	return rs.securityMiddleware(mux)
}

func (rs *remoteServer) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=()")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Vary", "Origin, Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site")
			h.Set("Cache-Control", "no-store")
			// Fetch Metadata & Origin isolation: reject cross-site API requests BEFORE auth.
			site := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			if site == "cross-site" {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
				u, err := url.Parse(orig)
				if err != nil || !strings.EqualFold(u.Host, r.Host) {
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
			}
		} else {
			h.Set("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return true
	}
	return strings.Contains(strings.ToLower(r.Header.Get("CF-Visitor")), `"https"`)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// rateLimitIP returns the client IP for login rate limiting. When our own local cloudflared
// tunnel forwards traffic from loopback, isolate buckets by CF-Connecting-IP so an internet
// scanner cannot lock out the owner's phone.
func (rs *remoteServer) rateLimitIP(r *http.Request) string {
	peer := strings.Trim(clientIP(r), "[]")
	if rs.tunnel != nil && rs.tunnel.isActive() {
		if ip := net.ParseIP(peer); ip != nil && ip.IsLoopback() {
			if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
				return cfIP
			}
		}
	}
	return peer
}

func (rs *remoteServer) checkRateLimitLocked(ip string, now time.Time) bool {
	cutoff := now.Add(-1 * time.Minute)
	hits := rs.failHits[ip]
	kept := hits[:0]
	for _, t := range hits {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(rs.failHits, ip)
		return true
	}
	rs.failHits[ip] = kept
	return len(kept) < maxAuthFailsPerMin
}

func (rs *remoteServer) recordAuthFailureLocked(ip string, now time.Time) {
	rs.failHits[ip] = append(rs.failHits[ip], now)
}

func (rs *remoteServer) verifyTokenLocked(candidate string) bool {
	tok := strings.TrimSpace(rs.token)
	cand := strings.TrimSpace(candidate)
	if tok == "" || cand == "" || len(tok) != len(cand) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(tok), []byte(cand)) == 1
}

func isTailscaleIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		return tailscaleIPv4Net != nil && tailscaleIPv4Net.Contains(ip4)
	}
	return tailscaleIPv6Net != nil && tailscaleIPv6Net.Contains(ip)
}

func computeSessionMAC(token, payload string) []byte {
	key := sha256.Sum256([]byte("sift-remote-session-v1:" + token))
	m := hmac.New(sha256.New, key[:])
	_, _ = m.Write([]byte(payload))
	return m.Sum(nil)
}

func (rs *remoteServer) isTrustedTailscaleRequest(r *http.Request) bool {
	rs.mu.Lock()
	trust := rs.trustTailscale && rs.bindMode == "tailscale"
	rs.mu.Unlock()
	if !trust {
		return false
	}
	// Strictly inspect TCP peer address (r.RemoteAddr); never trust spoofable X-Forwarded-For.
	ip := net.ParseIP(strings.Trim(clientIP(r), "[]"))
	return isTailscaleIP(ip)
}

func (rs *remoteServer) isAuthenticated(r *http.Request) bool {
	// 0. Optional single-user Tailscale private-network trust mode
	if rs.isTrustedTailscaleRequest(r) {
		return true
	}
	now := time.Now()
	// 1. Check Authorization: Bearer <token> (convenient for iOS Shortcuts)
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		rs.mu.Lock()
		ok := rs.verifyTokenLocked(auth[7:])
		rs.mu.Unlock()
		if ok {
			return true
		}
	}
	// 2. Check persistent HMAC-SHA256 signed HttpOnly session cookie
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.verifySessionLocked(c.Value, now)
}

func (rs *remoteServer) issueSessionLocked(now time.Time) (string, error) {
	if _, err := rs.ensureTokenLocked(); err != nil {
		return "", err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(b)
	exp := now.Add(sessionTTL).Unix()
	payload := fmt.Sprintf("v1.%d.%s", exp, nonce)
	sig := base64.RawURLEncoding.EncodeToString(computeSessionMAC(rs.token, payload))
	return payload + "." + sig, nil
}

func (rs *remoteServer) verifySessionLocked(cookieVal string, now time.Time) bool {
	if rs.token == "" {
		if _, err := rs.ensureTokenLocked(); err != nil || rs.token == "" {
			return false
		}
	}
	parts := strings.Split(cookieVal, ".")
	if len(parts) != 4 || parts[0] != "v1" || len(parts[2]) != 32 {
		return false
	}
	expUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || now.Unix() > expUnix {
		return false
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	payload := parts[0] + "." + parts[1] + "." + parts[2]
	wantSig := computeSessionMAC(rs.token, payload)
	if !hmac.Equal(gotSig, wantSig) {
		return false
	}
	nonce := parts[2]
	if revExp, revoked := rs.revokedNonces[nonce]; revoked {
		if now.After(revExp) {
			delete(rs.revokedNonces, nonce)
		} else {
			return false
		}
	}
	return true
}

func (rs *remoteServer) revokeSessionLocked(cookieVal string, now time.Time) {
	parts := strings.Split(cookieVal, ".")
	if len(parts) != 4 || parts[0] != "v1" || len(parts[2]) != 32 {
		return
	}
	expUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || now.Unix() > expUnix {
		return
	}
	for k, exp := range rs.revokedNonces {
		if now.After(exp) {
			delete(rs.revokedNonces, k)
		}
	}
	if len(rs.revokedNonces) >= maxRevokedNonces {
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range rs.revokedNonces {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey, oldestExp = k, exp
			}
		}
		if oldestKey != "" {
			delete(rs.revokedNonces, oldestKey)
		}
	}
	rs.revokedNonces[parts[2]] = time.Unix(expUnix, 0)
}

func (rs *remoteServer) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	trusted := rs.isTrustedTailscaleRequest(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"authenticated":    trusted || rs.isAuthenticated(r),
		"trustedTailscale": trusted,
		"appName":          sift.AppName,
		"appCnName":        sift.AppCnName,
		"appVersion":       rs.srv.appVersion,
	})
}

func (rs *remoteServer) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	ip := rs.rateLimitIP(r)
	now := time.Now()
	rs.mu.Lock()
	if !rs.checkRateLimitLocked(ip, now) {
		rs.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "尝试次数过多，请 1 分钟后再试"})
		return
	}
	rs.mu.Unlock()

	var body struct {
		Token string `json:"token"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}

	rs.mu.Lock()
	valid := rs.verifyTokenLocked(body.Token)
	if !valid {
		rs.recordAuthFailureLocked(ip, now)
		rs.mu.Unlock()
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "访问令牌无效"})
		return
	}
	sid, err := rs.issueSessionLocked(now)
	rs.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "创建会话失败"})
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (rs *remoteServer) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		rs.mu.Lock()
		rs.revokeSessionLocked(c.Value, time.Now())
		rs.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	w.Header().Set("Clear-Site-Data", `"cookies", "storage", "cache"`)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (rs *remoteServer) handleRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !rs.isAuthenticated(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "未登录或会话已过期"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRPCBodyBytes)
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的 JSON 请求"})
		return
	}
	req.Method = strings.TrimSpace(req.Method)
	if req.Method == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 method 参数"})
		return
	}
	if remoteBlockedMethods[req.Method] {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "该操作仅限桌面本机执行"})
		return
	}

	params := req.Params
	// Strip host-sensitive fields if settingsSave is called remotely.
	if req.Method == "settingsSave" && len(params) > 0 {
		m := decodeMap(params)
		if patch, ok := m["settings"].(map[string]any); ok {
			stripHostOnlySettings(patch)
			m["settings"] = patch
		} else {
			stripHostOnlySettings(m)
		}
		if cleaned, err := json.Marshal(m); err == nil {
			params = cleaned
		}
	}

	ctx, cancel := context.WithCancel(rs.srv.base)
	defer cancel()
	go func() {
		select {
		case <-r.Context().Done():
			cancel()
		case <-ctx.Done():
		}
	}()

	res, err := rs.srv.dispatch(ctx, req.Method, params)
	if err != nil {
		msg := sift.Redact(err.Error())
		if errors.Is(err, context.Canceled) {
			msg = "已取消"
		}
		writeJSON(w, http.StatusOK, map[string]any{"error": msg})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func stripHostOnlySettings(patch map[string]any) {
	delete(patch, "remote_enabled")
	delete(patch, "remote_bind")
	delete(patch, "remote_port")
	delete(patch, "download_dir")
	delete(patch, "close_to_tray")
	delete(patch, "open_dir_when_done")
}

func (rs *remoteServer) handleSSE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !rs.isAuthenticated(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := rs.hub.subscribe()
	defer unsub()

	rs.mu.Lock()
	sseStop := rs.sseStop
	rs.mu.Unlock()

	// Send initial ready snapshot so freshly connected mobile clients hydrate immediately.
	if rs.readyDataFn != nil {
		if b, err := json.Marshal(sseFrame{Channel: "both", Event: "ready", Data: rs.readyDataFn()}); err == nil {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-rs.srv.base.Done():
			return
		case <-sseStop:
			return
		case payload, ok := <-ch:
			if !ok {
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ---------------------------------------------------------------- Safe Range File Streaming

type remoteFileItem struct {
	Name        string `json:"name"`
	Rel         string `json:"rel"`
	Size        int64  `json:"size"`
	Mime        string `json:"mime"`
	URL         string `json:"url"`
	DownloadURL string `json:"downloadUrl"`
	Kind        string `json:"kind"` // "video" | "audio" | "image" | "markdown" | "other"
	IsPrimary   bool   `json:"isPrimary"`
}

func (rs *remoteServer) handleFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !rs.isAuthenticated(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	// Paths:
	//   /api/files/{id}
	//   /api/files/{id}/meta
	//   /api/files/{id}/asset/{rel...}
	rest := strings.TrimPrefix(r.URL.Path, "/api/files/")
	if rest == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.SplitN(rest, "/", 3)
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Invalid file ID", http.StatusBadRequest)
		return
	}

	row, owned, ok := rs.srv.hist.DownloadRecordForServing(id)
	if !ok {
		http.NotFound(w, r)
		return
	}

	if len(parts) == 2 && parts[1] == "meta" {
		items := collectServableFiles(id, row, owned)
		writeJSON(w, http.StatusOK, map[string]any{
			"id":          row.ID,
			"title":       row.Title,
			"platform":    row.Platform,
			"contentType": sift.InferContentType(*row),
			"files":       items,
		})
		return
	}

	var target string
	if len(parts) == 1 {
		target = resolvePrimaryServableFile(row, owned)
	} else if len(parts) == 3 && parts[1] == "asset" {
		target = resolveServableAsset(row, owned, parts[2])
	} else {
		http.NotFound(w, r)
		return
	}
	if target == "" {
		http.NotFound(w, r)
		return
	}

	f, err := os.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}

	// Strictly sandbox served user files so downloaded HTML/SVG cannot execute scripts in Sift's origin.
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	ct := detectServeMime(target)
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if r.URL.Query().Get("download") == "1" {
		base := filepath.Base(target)
		w.Header().Set("Content-Disposition", buildAttachmentHeader(base))
	}
	http.ServeContent(w, r, filepath.Base(target), st.ModTime(), f)
}

func buildAttachmentHeader(filename string) string {
	ascii := strings.Map(func(r rune) rune {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			return r
		}
		return '_'
	}, filename)
	if ascii == "" {
		ascii = "download"
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, url.PathEscape(filename))
}

func detectServeMime(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a", ".aac":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".md", ".txt", ".srt", ".vtt", ".ass", ".json", ".csv":
		return "text/plain; charset=utf-8"
	case ".pdf":
		return "application/pdf"
	}
	if m := mime.TypeByExtension(filepath.Ext(p)); m != "" {
		return m
	}
	return "application/octet-stream"
}

func classifyFileKind(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".mp4", ".m4v", ".webm", ".mov", ".mkv", ".ts":
		return "video"
	case ".mp3", ".m4a", ".aac", ".flac", ".ogg", ".opus", ".wav":
		return "audio"
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif":
		return "image"
	case ".md":
		return "markdown"
	default:
		return "other"
	}
}

func resolvePrimaryServableFile(row *sift.HistoryRow, owned []string) string {
	if row.Filepath != "" {
		if st, err := os.Stat(row.Filepath); err == nil && st.Mode().IsRegular() {
			return row.Filepath
		}
	}
	for _, p := range owned {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func isWithinResolvedDir(baseDir, candidate string) bool {
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return false
	}
	candAbs, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	if bReal, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseAbs = bReal
	}
	if cReal, err := filepath.EvalSymlinks(candAbs); err == nil {
		candAbs = cReal
	} else {
		return false
	}
	rel, err := filepath.Rel(baseAbs, candAbs)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func resolveServableAsset(row *sift.HistoryRow, owned []string, rawRel string) string {
	if rawRel == "" || strings.Contains(rawRel, "\x00") {
		return ""
	}
	cleanSlash := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+rawRel)), "/")
	if cleanSlash == "" || cleanSlash == "." || strings.HasPrefix(cleanSlash, "..") {
		return ""
	}
	// Check exact match against owned files or primary file first.
	for _, p := range append([]string{row.Filepath}, owned...) {
		if p == "" {
			continue
		}
		if filepath.Base(p) == cleanSlash {
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				return p
			}
		}
	}
	// Otherwise resolve strictly inside row.PackageDir (or directory row.Filepath for multi-file BT/gallery).
	roots := []string{}
	if row.PackageDir != "" {
		roots = append(roots, row.PackageDir)
	}
	if row.Filepath != "" {
		if st, err := os.Stat(row.Filepath); err == nil && st.IsDir() {
			roots = append(roots, row.Filepath)
		}
	}
	for _, root := range roots {
		cand := filepath.Join(root, filepath.FromSlash(cleanSlash))
		if !isWithinResolvedDir(root, cand) {
			continue
		}
		if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
			return cand
		}
	}
	return ""
}

func collectServableFiles(id int64, row *sift.HistoryRow, owned []string) []remoteFileItem {
	seen := map[string]bool{}
	var paths []string
	addPath := func(p string) {
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return
		}
		if realP, err := filepath.EvalSymlinks(abs); err == nil {
			abs = realP
		}
		if seen[abs] {
			return
		}
		st, err := os.Stat(abs)
		if err != nil || !st.Mode().IsRegular() {
			return
		}
		seen[abs] = true
		paths = append(paths, abs)
	}

	primaryAbs := ""
	if row.Filepath != "" {
		if st, err := os.Stat(row.Filepath); err == nil {
			if st.Mode().IsRegular() {
				addPath(row.Filepath)
				if len(paths) > 0 {
					primaryAbs = paths[0]
				}
			} else if st.IsDir() {
				_ = filepath.WalkDir(row.Filepath, func(p string, d fs.DirEntry, err error) error {
					if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
						return nil
					}
					if isWithinResolvedDir(row.Filepath, p) {
						addPath(p)
					}
					return nil
				})
			}
		}
	}
	for _, p := range owned {
		addPath(p)
	}
	// For gallery/markdown packages, also list assets inside PackageDir if owned was empty (legacy records).
	if len(paths) <= 1 && row.PackageDir != "" && (sift.InferContentType(*row) == "gallery") {
		_ = filepath.WalkDir(row.PackageDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			if isWithinResolvedDir(row.PackageDir, p) {
				addPath(p)
			}
			return nil
		})
	}

	rootBase := row.PackageDir
	if rootBase == "" && row.Filepath != "" {
		if st, err := os.Stat(row.Filepath); err == nil && st.IsDir() {
			rootBase = row.Filepath
		} else {
			rootBase = filepath.Dir(row.Filepath)
		}
	}
	if rootBase != "" {
		if abs, err := filepath.Abs(rootBase); err == nil {
			if realB, err := filepath.EvalSymlinks(abs); err == nil {
				rootBase = realB
			} else {
				rootBase = abs
			}
		}
	}

	items := make([]remoteFileItem, 0, len(paths))
	for _, abs := range paths {
		st, err := os.Stat(abs)
		if err != nil {
			continue
		}
		rel := filepath.Base(abs)
		if rootBase != "" {
			if r, err := filepath.Rel(rootBase, abs); err == nil && !strings.HasPrefix(r, "..") && !filepath.IsAbs(r) {
				rel = filepath.ToSlash(r)
			}
		}
		isPrimary := primaryAbs != "" && abs == primaryAbs
		var fileURL string
		if isPrimary {
			fileURL = fmt.Sprintf("/api/files/%d", id)
		} else {
			segs := strings.Split(rel, "/")
			for i := range segs {
				segs[i] = url.PathEscape(segs[i])
			}
			fileURL = fmt.Sprintf("/api/files/%d/asset/%s", id, strings.Join(segs, "/"))
		}
		items = append(items, remoteFileItem{
			Name:        filepath.Base(abs),
			Rel:         rel,
			Size:        st.Size(),
			Mime:        detectServeMime(abs),
			URL:         fileURL,
			DownloadURL: fileURL + "?download=1",
			Kind:        classifyFileKind(abs),
			IsPrimary:   isPrimary,
		})
	}
	return items
}

// ---------------------------------------------------------------- Static SPA Server

func (rs *remoteServer) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	webDir := rs.findWebDir()
	if webDir == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><title>Sift</title><body style="font-family:system-ui;padding:2rem"><h2>Sift Web UI 未就绪</h2><p>请先构建前端（<code>cd desktop &amp;&amp; npm run build</code>）或通过 <code>--web-dir</code> 指定静态文件目录。</p></body>`)
		return
	}

	clean := filepath.ToSlash(filepath.Clean("/" + r.URL.Path))
	if clean == "/" {
		clean = "/index.html"
	}
	cand := filepath.Join(webDir, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	if st, err := os.Stat(cand); err == nil && !st.IsDir() && isWithinResolvedDir(webDir, cand) {
		switch {
		case strings.HasPrefix(clean, "/assets/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case clean == "/sw.js" || clean == "/index.html" || clean == "/manifest.webmanifest":
			w.Header().Set("Cache-Control", "no-cache")
		}
		if clean == "/manifest.webmanifest" {
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
		}
		http.ServeFile(w, r, cand)
		return
	}
	// SPA fallback for client routes (never for missing static asset files with extensions)
	if !strings.Contains(filepath.Base(clean), ".") {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(webDir, "index.html"))
		return
	}
	http.NotFound(w, r)
}

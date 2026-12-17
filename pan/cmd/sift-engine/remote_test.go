package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"pandl/internal/sift"
)

func newTestRemoteEnv(t *testing.T, fixedToken string) (*server, *eventHub, *remoteServer, string) {
	t.Helper()
	dir := t.TempDir()
	webDir := filepath.Join(dir, "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html><title>Sift</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "manifest.webmanifest"), []byte(`{"name":"Sift"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	settings := sift.LoadSettings(dir)
	secrets := sift.NewSecretStore(dir)
	thumbs := sift.NewThumbCache(dir)
	hist, err := sift.OpenHistory(dir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hist.Close() })

	hub := newEventHub(nil, true)
	t.Cleanup(hub.closeAll)

	base, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)

	srv := &server{
		dataDir:    dir,
		appVersion: "2.7.0",
		settings:   settings,
		secrets:    secrets,
		thumbs:     thumbs,
		hist:       hist,
		hub:        hub,
		base:       base,
		stop:       stop,
		inflight:   map[int64]context.CancelFunc{},
	}
	rs := newRemoteServer(srv, hub, "", webDir, fixedToken, func() map[string]any {
		return map[string]any{"version": "2.7.0"}
	})
	rs.mu.Lock()
	if _, err := rs.ensureTokenLocked(); err != nil {
		rs.mu.Unlock()
		t.Fatal(err)
	}
	rs.sseStop = make(chan struct{})
	rs.mu.Unlock()
	srv.remote = rs
	t.Cleanup(rs.Stop)
	return srv, hub, rs, dir
}

func TestRemoteAuthSecurityHeadersAndBlockedRPCs(t *testing.T) {
	_, _, rs, _ := newTestRemoteEnv(t, "test-secret-token-0123456789")
	ts := httptest.NewServer(rs.routes())
	defer ts.Close()

	// 1. Unauthenticated endpoints reject with 401
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/rpc", `{"method":"ping"}`},
		{http.MethodGet, "/api/events", ""},
		{http.MethodGet, "/api/files/1", ""},
	} {
		req, _ := http.NewRequest(tc.method, ts.URL+tc.path, strings.NewReader(tc.body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s expected 401, got %d", tc.method, tc.path, resp.StatusCode)
		}
	}

	// 2. Fetch Metadata rejects cross-site API requests with 403 BEFORE auth
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Authorization", "Bearer test-secret-token-0123456789")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site request expected 403, got %d", resp.StatusCode)
	}

	// 3. Login sets hardened HttpOnly SameSite=Lax cookie (+ Secure behind HTTPS proxy)
	loginReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/login", strings.NewReader(`{"token":"test-secret-token-0123456789"}`))
	loginReq.Header.Set("X-Forwarded-Proto", "https")
	loginResp, err := http.DefaultClient.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login expected 200, got %d", loginResp.StatusCode)
	}
	cookies := loginResp.Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected session cookie: %+v", cookies)
	}
	sessionCookie := cookies[0]

	// 4. Allowed RPC succeeds with session cookie & Bearer token
	rpcReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	rpcReq.AddCookie(sessionCookie)
	rpcResp, err := http.DefaultClient.Do(rpcReq)
	if err != nil {
		t.Fatal(err)
	}
	var rpcBody struct {
		Result string `json:"result"`
		Error  string `json:"error"`
	}
	_ = json.NewDecoder(rpcResp.Body).Decode(&rpcBody)
	rpcResp.Body.Close()
	if rpcResp.StatusCode != http.StatusOK || rpcBody.Result != engineVersion || rpcBody.Error != "" {
		t.Fatalf("unexpected ping response: status=%d body=%+v", rpcResp.StatusCode, rpcBody)
	}

	// Bearer auth (iOS Shortcut flow)
	bearerReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"detectLinks","params":{"text":"https://www.bilibili.com/video/BV1xx411c7mD"}}`))
	bearerReq.Header.Set("Authorization", "Bearer test-secret-token-0123456789")
	bearerResp, err := http.DefaultClient.Do(bearerReq)
	if err != nil {
		t.Fatal(err)
	}
	bearerResp.Body.Close()
	if bearerResp.StatusCode != http.StatusOK {
		t.Fatalf("bearer RPC expected 200, got %d", bearerResp.StatusCode)
	}

	// 5. Host-only RPCs are blocked with 403 even when authenticated
	for _, method := range []string{"openPath", "revealPath", "openUrl", "shutdown", "remoteStatus", "remoteConfigure", "remoteRotateToken", "remoteRestartTunnel", "remoteInstallCloudflared", "botStatus", "botConfigure", "botTest"} {
		bReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"`+method+`"}`))
		bReq.AddCookie(sessionCookie)
		bResp, err := http.DefaultClient.Do(bReq)
		if err != nil {
			t.Fatal(err)
		}
		bResp.Body.Close()
		if bResp.StatusCode != http.StatusForbidden {
			t.Fatalf("blocked method %s expected 403, got %d", method, bResp.StatusCode)
		}
	}

	// 6. Logout revokes session and sends Clear-Site-Data
	outReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/logout", nil)
	outReq.AddCookie(sessionCookie)
	outResp, err := http.DefaultClient.Do(outReq)
	if err != nil {
		t.Fatal(err)
	}
	outResp.Body.Close()
	if !strings.Contains(outResp.Header.Get("Clear-Site-Data"), "cookies") {
		t.Fatalf("expected Clear-Site-Data header on logout, got %q", outResp.Header.Get("Clear-Site-Data"))
	}

	afterReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	afterReq.AddCookie(sessionCookie)
	afterResp, err := http.DefaultClient.Do(afterReq)
	if err != nil {
		t.Fatal(err)
	}
	afterResp.Body.Close()
	if afterResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked session expected 401, got %d", afterResp.StatusCode)
	}
}

func TestRemoteLoginRateLimitAndTokenRotation(t *testing.T) {
	_, _, rs, _ := newTestRemoteEnv(t, "")
	ts := httptest.NewServer(rs.routes())
	defer ts.Close()

	// Valid login with auto-generated token
	origToken := rs.Status().Token
	if len(origToken) < 20 {
		t.Fatalf("expected high-entropy auto token, got len=%d", len(origToken))
	}
	loginResp, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"token":"`+origToken+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK || len(loginResp.Cookies()) == 0 {
		t.Fatalf("initial login failed: %d", loginResp.StatusCode)
	}
	oldCookie := loginResp.Cookies()[0]

	// Rotate token invalidates old session immediately
	st, err := rs.RotateToken()
	if err != nil || st.Token == origToken {
		t.Fatalf("RotateToken failed: err=%v same=%v", err, st.Token == origToken)
	}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	req.AddCookie(oldCookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session after RotateToken expected 401, got %d", resp.StatusCode)
	}

	// Rate limit kicks in after maxAuthFailsPerMin failures
	for i := 0; i < maxAuthFailsPerMin; i++ {
		r, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"token":"wrong-token"}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d expected 401, got %d", i+1, r.StatusCode)
		}
	}
	r, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"token":"`+st.Token+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 rate limit, got %d", r.StatusCode)
	}
}

func TestRemoteRangeFileStreamingAndTraversalGuard(t *testing.T) {
	srv, _, rs, dir := newTestRemoteEnv(t, "stream-token-0123456789abcdef")
	ts := httptest.NewServer(rs.routes())
	defer ts.Close()

	pkgDir := filepath.Join(dir, "dl", "[B站-视频] Demo")
	assetDir := filepath.Join(pkgDir, "assets")
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(pkgDir, "demo.mp4")
	imgPath := filepath.Join(assetDir, "cover.jpg")
	secretOutside := filepath.Join(dir, "secret.txt")
	videoBytes := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if err := os.WriteFile(videoPath, videoBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, []byte("JFIF-IMG"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretOutside, []byte("TOP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	id, err := srv.hist.AddRecordWithPackage(
		"bili:demo", "Demo Video", "B站", "Tester", "https://bilibili.com/video/BV1",
		"1080P", videoPath, pkgDir, int64(len(videoBytes)), "video", 1, "", "video",
		videoPath, imgPath,
	)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Metadata lists primary video and owned asset
	metaReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/files/1/meta", nil)
	metaReq.Header.Set("Authorization", "Bearer stream-token-0123456789abcdef")
	metaResp, err := http.DefaultClient.Do(metaReq)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		ID    int64            `json:"id"`
		Files []remoteFileItem `json:"files"`
	}
	_ = json.NewDecoder(metaResp.Body).Decode(&meta)
	metaResp.Body.Close()
	if metaResp.StatusCode != http.StatusOK || meta.ID != id || len(meta.Files) != 2 {
		t.Fatalf("unexpected file meta: status=%d meta=%+v", metaResp.StatusCode, meta)
	}

	// 2. Range request returns 206 Partial Content + sandbox CSP
	rangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/files/1", nil)
	rangeReq.Header.Set("Authorization", "Bearer stream-token-0123456789abcdef")
	rangeReq.Header.Set("Range", "bytes=10-19")
	rangeResp, err := http.DefaultClient.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(rangeResp.Body)
	rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, []byte("ABCDEFGHIJ")) {
		t.Fatalf("range request failed: status=%d body=%q", rangeResp.StatusCode, string(body))
	}
	if rangeResp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("missing sandbox CSP on served file: %q", rangeResp.Header.Get("Content-Security-Policy"))
	}

	// 3. ?download=1 sets attachment Content-Disposition
	dlReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/files/1?download=1", nil)
	dlReq.Header.Set("Authorization", "Bearer stream-token-0123456789abcdef")
	dlResp, err := http.DefaultClient.Do(dlReq)
	if err != nil {
		t.Fatal(err)
	}
	dlResp.Body.Close()
	if !strings.HasPrefix(dlResp.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("expected attachment disposition, got %q", dlResp.Header.Get("Content-Disposition"))
	}

	// 4. Asset inside packageDir works; path traversal outside packageDir is rejected
	okAssetReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/files/1/asset/assets/cover.jpg", nil)
	okAssetReq.Header.Set("Authorization", "Bearer stream-token-0123456789abcdef")
	okAssetResp, err := http.DefaultClient.Do(okAssetReq)
	if err != nil {
		t.Fatal(err)
	}
	assetBytes, _ := io.ReadAll(okAssetResp.Body)
	okAssetResp.Body.Close()
	if okAssetResp.StatusCode != http.StatusOK || string(assetBytes) != "JFIF-IMG" {
		t.Fatalf("valid asset failed: status=%d body=%q", okAssetResp.StatusCode, string(assetBytes))
	}

	for _, bad := range []string{
		"/api/files/1/asset/../../secret.txt",
		"/api/files/1/asset/..%2f..%2fsecret.txt",
		"/api/files/999",
	} {
		badReq, _ := http.NewRequest(http.MethodGet, ts.URL+bad, nil)
		badReq.Header.Set("Authorization", "Bearer stream-token-0123456789abcdef")
		badResp, err := http.DefaultClient.Do(badReq)
		if err != nil {
			t.Fatal(err)
		}
		badResp.Body.Close()
		if badResp.StatusCode != http.StatusNotFound && badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("traversal/missing %s expected 404/400, got %d", bad, badResp.StatusCode)
		}
	}
}

func TestRemoteSSERealtimeBroadcastAndLiveLifecycle(t *testing.T) {
	_, hub, rs, _ := newTestRemoteEnv(t, "sse-token-0123456789abcdef")

	// Start on ephemeral localhost port via live server lifecycle
	if err := rs.startOnAddr("127.0.0.1:0", "localhost", 0); err != nil {
		t.Fatal(err)
	}
	st := rs.Status()
	if !st.Running || len(st.URLs) == 0 || !st.WebDirReady || st.QRDataURL == "" {
		t.Fatalf("unexpected live remote status: %+v", st)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, st.URLs[0]+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer sse-token-0123456789abcdef")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE expected 200, got %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	// First frame is initial ready event
	if !scanner.Scan() || !strings.Contains(scanner.Text(), `"event":"ready"`) {
		t.Fatalf("expected initial ready SSE frame, got %q", scanner.Text())
	}
	// Emit a live pan event and verify SSE receives it routed to channel="pan"
	hub.emit(event{Event: "tasks", Data: map[string]any{"updated": []string{"t1"}}})
	found := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, `"channel":"pan"`) && strings.Contains(line, `"event":"tasks"`) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("did not receive routed SSE pan event: err=%v", scanner.Err())
	}

	rs.Stop()
	if rs.Status().Running {
		t.Fatal("expected remote server stopped")
	}
}

func TestRemotePersistentSessionAcrossRestart(t *testing.T) {
	srv, hub, rs1, dir := newTestRemoteEnv(t, "")
	ts1 := httptest.NewServer(rs1.routes())

	tok := rs1.Status().Token
	loginResp, err := http.Post(ts1.URL+"/api/auth/login", "application/json", strings.NewReader(`{"token":"`+tok+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK || len(loginResp.Cookies()) == 0 {
		t.Fatalf("login failed: %d", loginResp.StatusCode)
	}
	cookie := loginResp.Cookies()[0]
	if cookie.MaxAge < int((89 * 24 * time.Hour).Seconds()) {
		t.Fatalf("expected 90-day session cookie MaxAge, got %d", cookie.MaxAge)
	}
	ts1.Close()

	// Simulate full desktop / engine restart with a fresh remoteServer sharing dataDir (remote_token.enc)
	rs2 := newRemoteServer(srv, hub, "", filepath.Join(dir, "web"), "", func() map[string]any {
		return map[string]any{"version": "2.7.0"}
	})
	t.Cleanup(rs2.Stop)
	ts2 := httptest.NewServer(rs2.routes())
	defer ts2.Close()

	// Cookie from rs1 must still authenticate seamlessly on rs2 without re-scanning
	req, _ := http.NewRequest(http.MethodPost, ts2.URL+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("persisted session expected 200 after restart, got %d", resp.StatusCode)
	}

	// Tampered cookie must be rejected
	badCookie := *cookie
	badCookie.Value = cookie.Value[:len(cookie.Value)-2] + "AA"
	badReq, _ := http.NewRequest(http.MethodPost, ts2.URL+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	badReq.AddCookie(&badCookie)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tampered session expected 401, got %d", badResp.StatusCode)
	}

	// RotateToken on rs2 must immediately invalidate persisted cookies
	if _, err := rs2.RotateToken(); err != nil {
		t.Fatal(err)
	}
	afterRotReq, _ := http.NewRequest(http.MethodPost, ts2.URL+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	afterRotReq.AddCookie(cookie)
	afterRotResp, err := http.DefaultClient.Do(afterRotReq)
	if err != nil {
		t.Fatal(err)
	}
	afterRotResp.Body.Close()
	if afterRotResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session after RotateToken expected 401, got %d", afterRotResp.StatusCode)
	}
}

func TestRemoteTrustTailscaleMode(t *testing.T) {
	_, _, rs, _ := newTestRemoteEnv(t, "ts-test-token-0123456789")
	handler := rs.routes()

	callStatus := func(remoteAddr, origin, secFetchSite, xff string) (*httptest.ResponseRecorder, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, "http://100.88.12.34:8787/api/auth/status", nil)
		req.RemoteAddr = remoteAddr
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if secFetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", secFetchSite)
		}
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr, out
	}

	// 1. Default OFF: Tailscale peer is NOT auto-authenticated
	rs.mu.Lock()
	rs.bindMode = "tailscale"
	rs.trustTailscale = false
	rs.mu.Unlock()
	rr, body := callStatus("100.88.12.34:54321", "", "", "")
	if rr.Code != http.StatusOK || body["authenticated"] != false || body["trustedTailscale"] != false {
		t.Fatalf("expected unauthenticated when trustTailscale=false, got code=%d body=%v", rr.Code, body)
	}

	// 2. Enabled in tailscale mode: Tailscale IPv4 & IPv6 peers auto-authenticate without token
	rs.mu.Lock()
	rs.bindMode = "tailscale"
	rs.trustTailscale = true
	rs.mu.Unlock()
	for _, peer := range []string{"100.88.12.34:54321", "[fd7a:115c:a1e0::1]:54321"} {
		rr, body = callStatus(peer, "", "", "")
		if rr.Code != http.StatusOK || body["authenticated"] != true || body["trustedTailscale"] != true {
			t.Fatalf("expected trusted auth for Tailscale peer %s, got code=%d body=%v", peer, rr.Code, body)
		}
		rpcReq := httptest.NewRequest(http.MethodPost, "http://100.88.12.34:8787/api/rpc", strings.NewReader(`{"method":"ping"}`))
		rpcReq.RemoteAddr = peer
		rpcRR := httptest.NewRecorder()
		handler.ServeHTTP(rpcRR, rpcReq)
		if rpcRR.Code != http.StatusOK {
			t.Fatalf("expected 200 RPC for Tailscale peer %s, got %d", peer, rpcRR.Code)
		}
	}

	// 3. Non-Tailscale peers (LAN / localhost) MUST NOT bypass auth even with spoofed X-Forwarded-For
	for _, peer := range []string{"192.168.1.50:54321", "127.0.0.1:54321"} {
		rr, body = callStatus(peer, "", "", "100.88.12.34")
		if rr.Code != http.StatusOK || body["authenticated"] != false || body["trustedTailscale"] != false {
			t.Fatalf("non-Tailscale peer %s bypassed auth! body=%v", peer, body)
		}
	}

	// 4. Cross-site Sec-Fetch-Site or mismatched Origin MUST still be blocked with 403 even from Tailscale IP
	rr, _ = callStatus("100.88.12.34:54321", "", "cross-site", "")
	if rr.Code != http.StatusForbidden {
		t.Fatalf("cross-site from Tailscale peer expected 403, got %d", rr.Code)
	}
	rr, _ = callStatus("100.88.12.34:54321", "https://evil.example", "", "")
	if rr.Code != http.StatusForbidden {
		t.Fatalf("mismatched Origin from Tailscale peer expected 403, got %d", rr.Code)
	}
	// Matching Origin succeeds
	rr, body = callStatus("100.88.12.34:54321", "http://100.88.12.34:8787", "same-origin", "")
	if rr.Code != http.StatusOK || body["authenticated"] != true {
		t.Fatalf("same-origin from Tailscale peer expected 200+auth, got code=%d body=%v", rr.Code, body)
	}

	// 5. Switching bindMode to lan or localhost disables Tailscale trust even if trustTailscale=true
	for _, bm := range []string{"lan", "localhost"} {
		rs.mu.Lock()
		rs.bindMode = bm
		rs.mu.Unlock()
		rr, body = callStatus("100.88.12.34:54321", "", "", "")
		if rr.Code != http.StatusOK || body["authenticated"] != false || body["trustedTailscale"] != false {
			t.Fatalf("bindMode=%s must not auto-trust Tailscale IP, got body=%v", bm, body)
		}
	}
}

func TestRemoteCloudflareTunnelLifecycleAndRateLimit(t *testing.T) {
	// 1. Verify NO_PROXY guard prevents local loopback origin from traversing HTTP proxy
	env := filteredNoProxyEnv([]string{"PATH=/usr/bin", "NO_PROXY=example.com"}, "http://127.0.0.1:7890")
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "NO_PROXY=127.0.0.1,localhost,::1") || !strings.Contains(joined, "HTTPS_PROXY=http://127.0.0.1:7890") {
		t.Fatalf("unexpected filtered env: %v", env)
	}

	// 2. Verify tunnel URL parsing waits for edge registration ("Registered tunnel connection") before reporting "running"
	_, _, rs, dir := newTestRemoteEnv(t, "cf-tunnel-token-0123456789")
	if runtime.GOOS != "windows" {
		fakeUnreg := filepath.Join(dir, "fake-cloudflared-unreg")
		unregScript := "#!/bin/sh\n" +
			"echo 'INF |  https://sift-not-registered-yet.trycloudflare.com  |' >&2\n" +
			"exec sleep 30\n"
		if err := os.WriteFile(fakeUnreg, []byte(unregScript), 0o755); err != nil {
			t.Fatal(err)
		}
		unregChanged := make(chan struct{}, 4)
		rs.tunnel.readyWait = 300 * time.Millisecond
		rs.tunnel.ensureRunning(fakeUnreg, "http://127.0.0.1:8787", "", false, func() {
			select {
			case unregChanged <- struct{}{}:
			default:
			}
		})
		pubURL, state, _ := rs.tunnel.snapshot()
		if state == "running" {
			t.Fatalf("unregistered tunnel must stay starting (not running) to avoid Error 1033: url=%q state=%q", pubURL, state)
		}
		unregDeadline := time.NewTimer(5 * time.Second)
		for pubURL == "" && state == "starting" {
			select {
			case <-unregChanged:
				pubURL, state, _ = rs.tunnel.snapshot()
			case <-unregDeadline.C:
				t.Fatalf("timed out waiting for unregistered tunnel URL: url=%q state=%q", pubURL, state)
			}
		}
		unregDeadline.Stop()
		if pubURL != "https://sift-not-registered-yet.trycloudflare.com" || state != "starting" {
			t.Fatalf("unregistered tunnel must stay starting (not running) to avoid Error 1033: url=%q state=%q", pubURL, state)
		}
		rs.tunnel.mu.Lock()
		unregDone := rs.tunnel.done
		rs.tunnel.mu.Unlock()
		rs.tunnel.stop()
		select {
		case <-unregDone:
		default:
			t.Fatal("unregistered tunnel subprocess or log reader did not exit cleanly on stop()")
		}

		fakeBin := filepath.Join(dir, "fake-cloudflared")
		script := "#!/bin/sh\n" +
			"echo 'INF |  https://sift-random-demo.trycloudflare.com  |' >&2\n" +
			"echo 'INF Registered tunnel connection connIndex=0 location=nrt17 protocol=quic' >&2\n" +
			"exec sleep 30\n"
		if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		changed := make(chan struct{}, 4)
		rs.tunnel.readyWait = 3 * time.Second
		rs.tunnel.ensureRunning(fakeBin, "http://127.0.0.1:8787", "", false, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
		pubURL, state, errMsg := rs.tunnel.snapshot()
		regDeadline := time.NewTimer(5 * time.Second)
		for (pubURL == "" || state == "starting") && errMsg == "" {
			select {
			case <-changed:
				pubURL, state, errMsg = rs.tunnel.snapshot()
			case <-regDeadline.C:
				t.Fatalf("timed out waiting for registered tunnel: url=%q state=%q err=%q", pubURL, state, errMsg)
			}
		}
		regDeadline.Stop()
		if pubURL != "https://sift-random-demo.trycloudflare.com" || state != "running" || errMsg != "" {
			t.Fatalf("unexpected tunnel snapshot: url=%q state=%q err=%q", pubURL, state, errMsg)
		}
		rs.tunnel.mu.Lock()
		regDone := rs.tunnel.done
		rs.tunnel.mu.Unlock()

		// 3. While tunnel is active over loopback, CF-Connecting-IP isolates rate limits per visitor
		handler := rs.routes()
		for i := 0; i < maxAuthFailsPerMin; i++ {
			req := httptest.NewRequest(http.MethodPost, "https://sift-random-demo.trycloudflare.com/api/auth/login", strings.NewReader(`{"token":"bad"}`))
			req.RemoteAddr = "127.0.0.1:51234"
			req.Header.Set("CF-Connecting-IP", "203.0.113.9")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("attacker attempt %d expected 401, got %d", i+1, rr.Code)
			}
		}
		// Attacker is now rate-limited (429)
		attReq := httptest.NewRequest(http.MethodPost, "https://sift-random-demo.trycloudflare.com/api/auth/login", strings.NewReader(`{"token":"cf-tunnel-token-0123456789"}`))
		attReq.RemoteAddr = "127.0.0.1:51235"
		attReq.Header.Set("CF-Connecting-IP", "203.0.113.9")
		attRR := httptest.NewRecorder()
		handler.ServeHTTP(attRR, attReq)
		if attRR.Code != http.StatusTooManyRequests {
			t.Fatalf("attacker expected 429, got %d", attRR.Code)
		}

		// Owner's phone on a different CF-Connecting-IP still logs in and receives Secure cookie via CF-Visitor
		ownReq := httptest.NewRequest(http.MethodPost, "https://sift-random-demo.trycloudflare.com/api/auth/login", strings.NewReader(`{"token":"cf-tunnel-token-0123456789"}`))
		ownReq.RemoteAddr = "127.0.0.1:51236"
		ownReq.Header.Set("CF-Connecting-IP", "198.51.100.7")
		ownReq.Header.Set("CF-Visitor", `{"scheme":"https"}`)
		ownRR := httptest.NewRecorder()
		handler.ServeHTTP(ownRR, ownReq)
		if ownRR.Code != http.StatusOK {
			t.Fatalf("owner login behind tunnel expected 200, got %d (%s)", ownRR.Code, ownRR.Body.String())
		}
		resCookies := ownRR.Result().Cookies()
		if len(resCookies) == 0 || !resCookies[0].Secure || !resCookies[0].HttpOnly {
			t.Fatalf("expected Secure+HttpOnly cookie behind CF-Visitor https, got %+v", resCookies)
		}

		// 4. Stopping tunnel kills child cleanly and clears URL
		rs.tunnel.stop()
		select {
		case <-regDone:
		default:
			t.Fatal("registered tunnel subprocess or log reader did not exit cleanly on stop()")
		}
		pubURL, state, _ = rs.tunnel.snapshot()
		if pubURL != "" || state != "" || rs.tunnel.isActive() {
			t.Fatalf("expected stopped tunnel, got url=%q state=%q active=%v", pubURL, state, rs.tunnel.isActive())
		}
	}
}

func TestRemoteTailscaleCompanionLoopbackAuthAndLifecycle(t *testing.T) {
	if !needCompanionLoopback("100.64.0.9:8787", "tailscale") {
		t.Fatal("expected Tailscale IP to require companion loopback listener")
	}
	if needCompanionLoopback("127.0.0.1:8787", "tailscale") {
		t.Fatal("loopback Tailscale fallback must not spawn duplicate loopback listener")
	}
	if needCompanionLoopback("0.0.0.0:8787", "lan") {
		t.Fatal("0.0.0.0 already serves loopback and must not spawn companion listener")
	}
	if got := primaryLoopbackAddr("0.0.0.0:8787", 8787); got != "127.0.0.1:8787" {
		t.Fatalf("primaryLoopbackAddr(0.0.0.0) = %q, want 127.0.0.1:8787", got)
	}
	if got := primaryLoopbackAddr("100.64.0.9:8787", 8787); got != "" {
		t.Fatalf("primaryLoopbackAddr(tailscale) = %q, want empty", got)
	}

	_, _, rs, _ := newTestRemoteEnv(t, "loopback-companion-token-012345")
	rs.mu.Lock()
	rs.trustTailscale = true
	rs.mu.Unlock()

	if err := rs.startOnAddrWithCompanion("127.0.0.1:0", "tailscale", 0, "127.0.0.1:0"); err != nil {
		t.Fatalf("startOnAddrWithCompanion: %v", err)
	}
	st := rs.Status()
	if !st.Running || st.ListenAddr == "" || st.LoopbackAddr == "" || st.LoopbackAddr == st.ListenAddr {
		t.Fatalf("expected distinct active primary and companion loopback listeners, got %+v", st)
	}

	// Unauthenticated request to companion loopback MUST be rejected with 401 even when trustTailscale=true
	noAuthReq, _ := http.NewRequest(http.MethodPost, "http://"+st.LoopbackAddr+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	noAuthResp, err := http.DefaultClient.Do(noAuthReq)
	if err != nil {
		t.Fatalf("loopback no-auth request failed: %v", err)
	}
	noAuthResp.Body.Close()
	if noAuthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("loopback without token expected 401 even with trustTailscale=true, got %d", noAuthResp.StatusCode)
	}

	// Authenticated Bearer request to companion loopback succeeds (sift-cli local bridge path)
	authReq, _ := http.NewRequest(http.MethodPost, "http://"+st.LoopbackAddr+"/api/rpc", strings.NewReader(`{"method":"capabilities"}`))
	authReq.Header.Set("Authorization", "Bearer loopback-companion-token-012345")
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil {
		t.Fatalf("loopback auth request failed: %v", err)
	}
	var capBody struct {
		Result map[string]any `json:"result"`
		Error  string         `json:"error"`
	}
	_ = json.NewDecoder(authResp.Body).Decode(&capBody)
	authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK || capBody.Error != "" || capBody.Result["subtitleSearch"] != true {
		t.Fatalf("companion loopback capabilities failed: status=%d body=%+v", authResp.StatusCode, capBody)
	}

	// Stop closes BOTH primary and companion listeners cleanly
	loopAddr := st.LoopbackAddr
	rs.Stop()
	if rs.Status().Running || rs.Status().LoopbackAddr != "" {
		t.Fatalf("expected stopped remote status with empty loopbackAddr, got %+v", rs.Status())
	}
	afterReq, _ := http.NewRequest(http.MethodPost, "http://"+loopAddr+"/api/rpc", strings.NewReader(`{"method":"ping"}`))
	afterReq.Header.Set("Authorization", "Bearer loopback-companion-token-012345")
	if resp, err := (&http.Client{Timeout: 500 * time.Millisecond}).Do(afterReq); err == nil {
		resp.Body.Close()
		t.Fatalf("expected companion loopback listener closed after Stop(), got status %d", resp.StatusCode)
	}
}

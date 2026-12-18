package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"pandl/internal/config"
	"pandl/internal/core"
	"pandl/internal/sift"
)

func TestRemoteCapabilitiesRPC(t *testing.T) {
	_, _, rs, _ := newTestRemoteEnv(t, "cap-secret-token-0123456789")
	ts := httptest.NewServer(rs.routes())
	defer ts.Close()

	// Unauthenticated request rejected with 401
	unauthReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"capabilities"}`))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", unauthResp.StatusCode)
	}

	// Authenticated request returns full capability map
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/rpc", strings.NewReader(`{"method":"capabilities","params":{}}`))
	req.Header.Set("Authorization", "Bearer cap-secret-token-0123456789")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var body struct {
		Error  string `json:"error"`
		Result struct {
			EngineVersion        string `json:"engineVersion"`
			HTTPRPC              bool   `json:"httpRpc"`
			SSE                  bool   `json:"sse"`
			SubtitleSearch       bool   `json:"subtitleSearch"`
			SectionSubtitleAlign bool   `json:"sectionSubtitleAlign"`
			NativeSectionClip    bool   `json:"nativeSectionClip"`
			ClientRequestID      bool   `json:"clientRequestId"`
			ReadOnlyParse        bool   `json:"readOnlyParse"`
			IsolateParseEvents   bool   `json:"isolateParseEvents"`
			SubtitleStatus       bool   `json:"subtitleStatus"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	r := body.Result
	if body.Error != "" || r.EngineVersion != engineVersion ||
		!r.HTTPRPC || !r.SSE || !r.SubtitleSearch || !r.SectionSubtitleAlign ||
		!r.NativeSectionClip || !r.ClientRequestID || !r.ReadOnlyParse ||
		!r.IsolateParseEvents || !r.SubtitleStatus {
		t.Fatalf("unexpected capabilities payload: %+v", body)
	}
}

func TestSettingsSaveSyncsSpeedLimitAcrossEngines(t *testing.T) {
	dir := t.TempDir()
	panDir := filepath.Join(dir, "pan")
	dlDir := filepath.Join(dir, "downloads")
	settings := sift.LoadSettings(dir)
	secrets := sift.NewSecretStore(dir)
	thumbs := sift.NewThumbCache(dir)
	hist, err := sift.OpenHistory(dir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()

	prot, err := secrets.PanProtector()
	if err != nil {
		t.Fatal(err)
	}
	hub := newEventHub(nil, true)
	defer hub.closeAll()
	bridge := newBridge(hub)
	defer bridge.close()

	media := sift.NewMediaEngine(dir, settings, secrets, hist, thumbs, nil, nil, nil, func(string, any) {})
	defer media.Shutdown()

	panCore, err := core.New(core.Options{
		Interactive: false,
		DataDir:     panDir,
		Defaults:    config.Defaults(dlDir),
		Events:      bridge,
		Protector:   prot,
		AppVersion:  engineVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer panCore.Close()

	srv := &server{
		dataDir:    dir,
		panDataDir: panDir,
		appVersion: engineVersion,
		settings:   settings,
		secrets:    secrets,
		thumbs:     thumbs,
		hist:       hist,
		media:      media,
		pan:        panCore,
		hub:        hub,
	}

	// Update speed_limit_kbps to 5120 (5 MB/s) via settingsSave RPC
	res, err := srv.dispatch(context.Background(), "settingsSave", json.RawMessage(`{"settings":{"speed_limit_kbps":5120,"download_dir":`+strconvQuote(dlDir)+`}}`))
	if err != nil {
		t.Fatalf("settingsSave(5120): %v", err)
	}
	gotSettings, ok := res.(sift.Settings)
	if !ok || gotSettings.SpeedLimitKBPS != 5120 {
		t.Fatalf("expected updated speed_limit_kbps=5120, got %#v", res)
	}
	if media.SpeedLimitBytesPerSec() != 5120*1024 {
		t.Fatalf("expected media limiter=5242880 B/s, got %d", media.SpeedLimitBytesPerSec())
	}
	if panCore.Queue.Settings().SpeedLimitKB != 5120 {
		t.Fatalf("expected pan queue SpeedLimitKB=5120, got %d", panCore.Queue.Settings().SpeedLimitKB)
	}

	// Reset back to unlimited (0)
	res2, err := srv.dispatch(context.Background(), "settingsSave", json.RawMessage(`{"settings":{"speed_limit_kbps":0}}`))
	if err != nil {
		t.Fatalf("settingsSave(0): %v", err)
	}
	if got2, ok := res2.(sift.Settings); !ok || got2.SpeedLimitKBPS != 0 {
		t.Fatalf("expected speed_limit_kbps=0, got %#v", res2)
	}
	if media.SpeedLimitBytesPerSec() != 0 {
		t.Fatalf("expected media limiter=0, got %d", media.SpeedLimitBytesPerSec())
	}
	if panCore.Queue.Settings().SpeedLimitKB != 0 {
		t.Fatalf("expected pan queue SpeedLimitKB=0, got %d", panCore.Queue.Settings().SpeedLimitKB)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

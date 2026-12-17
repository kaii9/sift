package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

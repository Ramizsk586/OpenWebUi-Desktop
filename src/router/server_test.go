package router

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestManager() *Manager {
	return &Manager{
		store:  configStore{cfg: DefaultConfig()},
		rot:    newRotationState(),
		client: &http.Client{},
	}
}

func TestNormalizeAPIPath(t *testing.T) {
	cases := map[string]string{
		"":                         "/",
		"/":                        "/",
		"/v1/":                     "/v1",
		"/v1//models":              "/v1/models",
		"/v1/models/":              "/v1/models",
		"/v1//chat/completions/":   "/v1/chat/completions",
		"/v1/models/google/gemini": "/v1/models/google/gemini",
		"models/":                  "/models",
	}
	for in, want := range cases {
		if got := normalizeAPIPath(in); got != want {
			t.Errorf("normalizeAPIPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEndpointNoAPIKeyAndCORS(t *testing.T) {
	m := newTestManager()
	m.upsertHealthyModel(ModelStatus{
		ID:        "gemini-2.5-flash",
		FullID:    "google/gemini-2.5-flash",
		Provider:  ProviderGoogle,
		Healthy:   true,
		LatencyMs: 120,
	})
	m.upsertHealthyModel(ModelStatus{
		ID:       "broken-model",
		FullID:   "google/broken-model",
		Provider: ProviderGoogle,
		Healthy:  false,
	})

	h := m.buildHandler()

	// Root and /v1 info advertise no API key required.
	for _, path := range []string{"/", "/v1", "/v1/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		var info map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatalf("GET %s: invalid JSON: %v", path, err)
		}
		if info["auth"] != "none" || info["api_key_required"] != false {
			t.Fatalf("GET %s: unexpected auth info: %+v", path, info)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("GET %s without Origin should not set ACAO wildcard, got %q", path, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}

	// Loopback browser origins receive reflected CORS headers; non-loopback origins are blocked (403).
	for _, orig := range []string{"http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		req.Header.Set("Origin", orig)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != orig || rec.Header().Get("Vary") != "Origin" {
			t.Fatalf("GET /v1/models Origin=%q: status=%d acao=%q vary=%q", orig, rec.Code, rec.Header().Get("Access-Control-Allow-Origin"), rec.Header().Get("Vary"))
		}
	}
	evilReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))
	evilReq.Header.Set("Origin", "https://evil.example")
	evilRec := httptest.NewRecorder()
	h.ServeHTTP(evilRec, evilReq)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Origin, got %d body=%s", evilRec.Code, evilRec.Body.String())
	}

	// Health checks work with and without /v1 prefix.
	for _, path := range []string{"/health", "/v1/health"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"api_key_required":false`) {
			t.Fatalf("GET %s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	// Model listing works without Authorization header, with empty Bearer, and with dummy key,
	// including trailing/repeated slashes (no 301 redirect).
	authHeaders := []string{"", "Bearer ", "Bearer not-needed"}
	for _, path := range []string{"/v1/models", "/models", "/v1//models", "/v1/models/"} {
		for _, auth := range authHeaders {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s (auth=%q): status=%d body=%s", path, auth, rec.Code, rec.Body.String())
			}
			var resp struct {
				Object string           `json:"object"`
				Data   []map[string]any `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("GET %s: invalid json: %v", path, err)
			}
			if resp.Object != "list" || len(resp.Data) != 1 || resp.Data[0]["id"] != "google/gemini-2.5-flash" {
				t.Fatalf("GET %s: unexpected models response: %+v", path, resp)
			}
		}
	}

	// Single model lookup supports provider/model IDs and returns JSON 404 for unknown models.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models/google/gemini-2.5-flash", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"google/gemini-2.5-flash"`) {
		t.Fatalf("GET model by full id: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models/missing-model", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("GET missing model: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// OPTIONS CORS preflight succeeds with 204 for loopback Origin and blocks external Origin.
	optReq := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	optReq.Header.Set("Origin", "http://localhost:8080")
	optReq.Header.Set("Access-Control-Request-Headers", "content-type, authorization")
	optRec := httptest.NewRecorder()
	h.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS status=%d, want 204", optRec.Code)
	}
	if optRec.Header().Get("Access-Control-Allow-Headers") != "content-type, authorization" {
		t.Fatalf("OPTIONS allow-headers=%q", optRec.Header().Get("Access-Control-Allow-Headers"))
	}
	evilOpt := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	evilOpt.Header.Set("Origin", "https://evil.example")
	evilOptRec := httptest.NewRecorder()
	h.ServeHTTP(evilOptRec, evilOpt)
	if evilOptRec.Code != http.StatusForbidden {
		t.Fatalf("OPTIONS external origin status=%d, want 403", evilOptRec.Code)
	}

	// POST /v1//chat/completions and /chat/completions work without 301 redirect or API key.
	for _, path := range []string{"/v1/chat/completions", "/chat/completions", "/v1//chat/completions"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"google/gemini-2.5-flash","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		// No accounts configured in test manager, so expect 502 JSON error (never 301/401/404/405).
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "no enabled") {
			t.Fatalf("POST %s: status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	// Wrong HTTP method returns OpenAI-style JSON 405.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil))
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("GET /v1/chat/completions: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Oversized request body returns 413 instead of misleading invalid JSON.
	big := strings.Repeat("a", (10<<20)+16)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"x":"`+big+`"}`)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST status=%d, want 413", rec.Code)
	}

	// Unknown route returns OpenAI-style JSON 404.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/does-not-exist", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("GET unknown: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCancelOAuth(t *testing.T) {
	m := newTestManager()
	cancelled := false
	m.oauthPending = true
	m.oauthAttemptID = 3
	m.oauthCancel = func() { cancelled = true }
	m.CancelOAuth()
	if !cancelled || m.oauthPending || m.oauthCancel != nil || m.oauthAttemptID != 4 || m.oauthStatus != "Sign-in cancelled." {
		t.Fatalf("unexpected state after CancelOAuth: cancelled=%v pending=%v attempt=%d status=%q", cancelled, m.oauthPending, m.oauthAttemptID, m.oauthStatus)
	}
}

func TestStartStopAndPortConflict(t *testing.T) {
	// Reserve an ephemeral port to test port-conflict reporting deterministically.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}
	port := blocker.Addr().(*net.TCPAddr).Port

	m := newTestManager()
	m.store.cfg.Port = port
	m.Start()
	if snap := m.Snapshot(); snap.Status != StatusStopped || !strings.Contains(snap.StatusMsg, "Server error:") {
		_ = blocker.Close()
		t.Fatalf("expected stopped with bind error on busy port, got status=%v msg=%q", snap.Status, snap.StatusMsg)
	}

	_ = blocker.Close()
	m.Start()
	defer m.Stop()
	snap := m.Snapshot()
	if snap.Status != StatusRunning {
		t.Fatalf("expected running after freeing port, got status=%v msg=%q", snap.Status, snap.StatusMsg)
	}
	if !strings.Contains(snap.StatusMsg, "no API key required") {
		t.Fatalf("expected no-API-key message, got %q", snap.StatusMsg)
	}

	resp, err := http.Get(snap.BaseURL + "/models")
	if err != nil {
		t.Fatalf("GET %s/models failed: %v", snap.BaseURL, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s/models status=%d, want 200", snap.BaseURL, resp.StatusCode)
	}
}

func TestAutoProbeRunsOncePerAppSession(t *testing.T) {
	m := newTestManager()
	m.store.cfg.Accounts = []Account{
		{ID: "acct-1", Provider: ProviderGoogle, AuthType: AuthAPIKey, APIKey: "k", Enabled: true},
	}

	// First check triggers auto-probe once.
	if !m.shouldAutoProbe() {
		t.Fatalf("expected first shouldAutoProbe() to return true")
	}
	// Even with 0 healthy models (e.g. after Stop + Start in the same app session), it must not auto-probe again.
	if m.shouldAutoProbe() {
		t.Fatalf("expected second shouldAutoProbe() in same Manager session to return false")
	}

	// A new Manager (simulating an app restart) refreshes once again.
	restarted := newTestManager()
	restarted.store.cfg.Accounts = m.store.cfg.Accounts
	if !restarted.shouldAutoProbe() {
		t.Fatalf("expected shouldAutoProbe() to return true on fresh Manager instance")
	}

	// If a full ProbeAll("") already ran (autoProbed set), Start/shouldAutoProbe skips duplicate probing.
	manual := newTestManager()
	manual.store.cfg.Accounts = m.store.cfg.Accounts
	manual.autoProbed = true
	if manual.shouldAutoProbe() {
		t.Fatalf("expected shouldAutoProbe() to return false when autoProbed is already set")
	}
}

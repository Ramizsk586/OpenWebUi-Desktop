package router

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func signTestJWT(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	unsigned := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestParseEarliestRefreshMs(t *testing.T) {
	if got := parseEarliestRefreshMs(float64(1700000000)); got != 1700000000*1000 {
		t.Fatalf("float64 unix sec = %d, want %d", got, int64(1700000000)*1000)
	}
	if got := parseEarliestRefreshMs(int64(1700000123)); got != 1700000123*1000 {
		t.Fatalf("int64 unix sec = %d, want %d", got, int64(1700000123)*1000)
	}
	rfc := "2026-01-02T03:04:05Z"
	want, _ := time.Parse(time.RFC3339, rfc)
	if got := parseEarliestRefreshMs(rfc); got != want.UnixMilli() {
		t.Fatalf("RFC3339 = %d, want %d", got, want.UnixMilli())
	}
	for _, bad := range []any{"", "not-a-date", float64(0), float64(-1), nil} {
		if got := parseEarliestRefreshMs(bad); got != 0 {
			t.Fatalf("parseEarliestRefreshMs(%#v) = %d, want 0", bad, got)
		}
	}
}

func TestChatGPTErrorParsingAndFormatting(t *testing.T) {
	detailBody := []byte(`{"detail":"Subscription sharing quota reached"}`)
	if got := extractAPIErrorMessage(detailBody); got != "Subscription sharing quota reached" {
		t.Fatalf("extractAPIErrorMessage detail = %q", got)
	}

	limitBody := []byte(`{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"limit hit"}}`)
	code := extractAPIErrorCode(limitBody)
	if code != chatgptCodeUsageLimit {
		t.Fatalf("extractAPIErrorCode = %q, want %q", code, chatgptCodeUsageLimit)
	}
	if got := formatChatGPTErrorMessage(code, extractAPIErrorMessage(limitBody)); !strings.Contains(got, ChatGPTUsageURL) {
		t.Fatalf("formatChatGPTErrorMessage usage limit = %q, want URL %q", got, ChatGPTUsageURL)
	}

	if got := formatChatGPTErrorMessage(chatgptCodeUserNotElig, "raw"); !strings.Contains(got, "unavailable") {
		t.Fatalf("user_not_eligible = %q", got)
	}
	if got := formatChatGPTErrorMessage(chatgptCodeScopeNotAuth, "raw"); !strings.Contains(got, "Re-auth") {
		t.Fatalf("scope_not_authorized = %q", got)
	}
	if got := formatChatGPTErrorMessage(chatgptCodeRouteNotSupp, "raw"); !strings.Contains(got, "API route") {
		t.Fatalf("route_not_supported = %q", got)
	}

	if sanitizeOAuthErrorCode("INVALID_GRANT") != "invalid_grant" {
		t.Fatalf("expected sanitized invalid_grant")
	}
	if sanitizeOAuthErrorCode("bad code\nsecret") != "" {
		t.Fatalf("expected invalid error code to be dropped")
	}
}

func TestAccountStatusTextReauthNeeded(t *testing.T) {
	acct := Account{
		Provider: ProviderChatGPT,
		AuthType: AuthChatGPTSIWC,
		ClientID: "oaiapp_test123",
		Enabled:  true,
	}
	if got := acct.StatusText(time.Now().UnixMilli()); got != "Re-auth needed" {
		t.Fatalf("StatusText = %q, want %q", got, "Re-auth needed")
	}
}

func TestVerifyOpenAIIDTokenWithURL(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	nB64 := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
	eB64 := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())

	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{
				{"kty": "RSA", "kid": "k1", "alg": "RS256", "n": nB64, "e": eB64},
				{"kty": "RSA", "kid": "k-wrong-alg", "alg": "RS512", "n": nB64, "e": eB64},
			},
		})
	}))
	defer jwksSrv.Close()

	now := time.Now().Unix()
	baseClaims := func() map[string]any {
		return map[string]any{
			"iss":   chatgptIssuer,
			"sub":   "user-123",
			"aud":   "oaiapp_test123",
			"exp":   now + 600,
			"iat":   now - 5,
			"nonce": "n-abc",
			"email": "u@example.com",
		}
	}

	validTok := signTestJWT(t, key, map[string]any{"alg": "RS256", "kid": "k1"}, baseClaims())
	claims, err := verifyOpenAIIDTokenWithURL(jwksSrv.Client(), jwksSrv.URL, validTok, "oaiapp_test123", "n-abc")
	if err != nil || claims.Sub != "user-123" || claims.Email != "u@example.com" {
		t.Fatalf("expected valid token, got claims=%+v err=%v", claims, err)
	}

	cases := []struct {
		name   string
		header map[string]any
		mutate func(map[string]any)
	}{
		{"wrong_aud", map[string]any{"alg": "RS256", "kid": "k1"}, func(c map[string]any) { c["aud"] = "oaiapp_other" }},
		{"wrong_nonce", map[string]any{"alg": "RS256", "kid": "k1"}, func(c map[string]any) { c["nonce"] = "wrong" }},
		{"expired", map[string]any{"alg": "RS256", "kid": "k1"}, func(c map[string]any) { c["exp"] = now - 120 }},
		{"future_iat", map[string]any{"alg": "RS256", "kid": "k1"}, func(c map[string]any) { c["iat"] = now + 180 }},
		{"missing_sub", map[string]any{"alg": "RS256", "kid": "k1"}, func(c map[string]any) { delete(c, "sub") }},
		{"non_rs256_jwk", map[string]any{"alg": "RS256", "kid": "k-wrong-alg"}, func(c map[string]any) {}},
	}
	for _, tc := range cases {
		c := baseClaims()
		tc.mutate(c)
		tok := signTestJWT(t, key, tc.header, c)
		if _, err := verifyOpenAIIDTokenWithURL(jwksSrv.Client(), jwksSrv.URL, tok, "oaiapp_test123", "n-abc"); err == nil {
			t.Errorf("case %s: expected verification error, got nil", tc.name)
		}
	}
}

func TestWriteResponsesAsOpenAISSEAndJSON(t *testing.T) {
	// SSE response.failed emits an upstream error event before [DONE].
	failedStream := strings.Join([]string{
		`data: {"type":"response.created"}`,
		`data: {"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"quota"}}}`,
		"",
	}, "\n")
	rec := httptest.NewRecorder()
	writeResponsesAsOpenAISSE(rec, strings.NewReader(failedStream), "chatgpt/gpt-5")
	if !strings.Contains(rec.Body.String(), ChatGPTUsageURL) || !strings.Contains(rec.Body.String(), `"upstream_error"`) || !strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("SSE response.failed body = %s", rec.Body.String())
	}

	// SSE response.incomplete sets finish_reason=length.
	incStream := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"partial"}`,
		`data: {"type":"response.incomplete"}`,
		"",
	}, "\n")
	rec = httptest.NewRecorder()
	writeResponsesAsOpenAISSE(rec, strings.NewReader(incStream), "chatgpt/gpt-5")
	if !strings.Contains(rec.Body.String(), `"finish_reason":"length"`) {
		t.Fatalf("SSE response.incomplete body = %s", rec.Body.String())
	}

	// SSE premature EOF emits an error event.
	rec = httptest.NewRecorder()
	writeResponsesAsOpenAISSE(rec, strings.NewReader(`data: {"type":"response.created"}`+"\n"), "chatgpt/gpt-5")
	if !strings.Contains(rec.Body.String(), "ended before response.completed") {
		t.Fatalf("SSE premature EOF body = %s", rec.Body.String())
	}

	// JSON premature EOF without response.completed returns error.
	rec = httptest.NewRecorder()
	if err := writeResponsesAsOpenAIJSON(rec, strings.NewReader(`data: {"type":"response.created"}`+"\n"), "chatgpt/gpt-5"); err == nil {
		t.Fatalf("expected error on JSON premature EOF")
	}

	// JSON response.incomplete returns finish_reason=length.
	rec = httptest.NewRecorder()
	if err := writeResponsesAsOpenAIJSON(rec, strings.NewReader(incStream), "chatgpt/gpt-5"); err != nil {
		t.Fatalf("unexpected error on JSON response.incomplete: %v", err)
	}
	if !strings.Contains(rec.Body.String(), `"finish_reason":"length"`) || !strings.Contains(rec.Body.String(), `"partial"`) {
		t.Fatalf("JSON response.incomplete body = %s", rec.Body.String())
	}
}

func TestFetchChatGPTModelIDsVisibilityFilter(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("User-Agent") != chatgptAgentNameHint {
				t.Errorf("User-Agent = %q, want %q", r.Header.Get("User-Agent"), chatgptAgentNameHint)
			}
			body := `{"models":[
				{"slug":"gpt-5-alpha","visibility":"list"},
				{"slug":"hidden-model","visibility":"hide"},
				{"slug":"gpt-5-beta","visibility":"list"},
				{"slug":"gpt-5-alpha","visibility":"list"}
			],"data":[{"id":"fallback-should-not-appear"}]}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	ids, err := fetchChatGPTModelIDs(client, "test-token")
	if err != nil {
		t.Fatalf("fetchChatGPTModelIDs error: %v", err)
	}
	want := []string{"gpt-5-alpha", "gpt-5-beta"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", ids, want)
	}
}

func TestHandleChatCompletionsChatGPTSIWCErrors(t *testing.T) {
	newSIWCManager := func(status int, body string, rtCalls *int) *Manager {
		m := newTestManager()
		m.store.cfg.Accounts = []Account{
			{
				ID:          "cg-1",
				Provider:    ProviderChatGPT,
				AuthType:    AuthChatGPTSIWC,
				Label:       "acct1",
				ClientID:    "oaiapp_one",
				Scopes:      chatgptScopes,
				AccessToken: "tok-1",
				ExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
				Enabled:     true,
			},
			{
				ID:          "cg-2",
				Provider:    ProviderChatGPT,
				AuthType:    AuthChatGPTSIWC,
				Label:       "acct2",
				ClientID:    "oaiapp_two",
				Scopes:      chatgptScopes,
				AccessToken: "tok-2",
				ExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
				Enabled:     true,
			},
		}
		m.client = &http.Client{
			Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
				*rtCalls++
				return &http.Response{
					StatusCode: status,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		}
		return m
	}

	reqBody := `{"model":"chatgpt/gpt-5","messages":[{"role":"user","content":"hi"}]}`

	// Non-retryable 403 stops immediately without rotating to acct2.
	calls := 0
	m := newSIWCManager(http.StatusForbidden, `{"error":{"code":"subscription_sharing_route_not_supported","message":"nope"}}`, &calls)
	rec := httptest.NewRecorder()
	m.buildHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqBody)))
	if calls != 1 || rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), chatgptCodeRouteNotSupp) {
		t.Fatalf("non-retryable 403: calls=%d status=%d body=%s", calls, rec.Code, rec.Body.String())
	}

	// 400 unsupported capability returns formatted message and code.
	calls = 0
	m = newSIWCManager(http.StatusBadRequest, `{"error":{"code":"subscription_sharing_unsupported_capability","message":"vision disabled"}}`, &calls)
	rec = httptest.NewRecorder()
	m.buildHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqBody)))
	if calls != 1 || rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "vision disabled") || !strings.Contains(rec.Body.String(), chatgptCodeUnsupportedCap) {
		t.Fatalf("400 unsupported capability: calls=%d status=%d body=%s", calls, rec.Code, rec.Body.String())
	}

	// 429 usage limit rotates across accounts, formats usage URL, and applies max cooldown.
	calls = 0
	m = newSIWCManager(http.StatusTooManyRequests, `{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"limit hit"}}`, &calls)
	rec = httptest.NewRecorder()
	m.buildHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqBody)))
	if calls != 2 || rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), ChatGPTUsageURL) {
		t.Fatalf("429 usage limit: calls=%d status=%d body=%s", calls, rec.Code, rec.Body.String())
	}
	minExpectedCD := time.Now().Add(transientCooldownMax - 5*time.Second).UnixMilli()
	if m.store.cfg.Accounts[0].CooldownUntilMs < minExpectedCD {
		t.Fatalf("expected long cooldown on usage limit, got %d < %d", m.store.cfg.Accounts[0].CooldownUntilMs, minExpectedCD)
	}
}

func TestRefreshLockFor(t *testing.T) {
	m := newTestManager()
	l1a := m.refreshLockFor("a")
	l1b := m.refreshLockFor("a")
	l2 := m.refreshLockFor("b")
	if l1a != l1b {
		t.Fatalf("expected same mutex for same account ID")
	}
	if l1a == l2 {
		t.Fatalf("expected distinct mutexes for different account IDs")
	}
}

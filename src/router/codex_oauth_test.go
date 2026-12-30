package router

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func makeFakeJWT(claims map[string]any) string {
	h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	cb, _ := json.Marshal(claims)
	return h + "." + base64.RawURLEncoding.EncodeToString(cb) + ".sig"
}

func TestBuildCodexAuthURL(t *testing.T) {
	raw := buildCodexAuthURL("state-123", "challenge-xyz")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	if u.Scheme+"://"+u.Host+u.Path != codexAuthURL {
		t.Fatalf("unexpected base URL: %s", raw)
	}
	q := u.Query()
	checks := map[string]string{
		"response_type":              "code",
		"client_id":                  codexClientID,
		"redirect_uri":               codexRedirectURI,
		"scope":                      codexScopes,
		"code_challenge":             "challenge-xyz",
		"code_challenge_method":      "S256",
		"id_token_add_organizations": "true",
		"codex_cli_simplified_flow":  "true",
		"originator":                 codexOriginator,
		"prompt":                     "login",
		"state":                      "state-123",
	}
	for k, want := range checks {
		if got := q.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	if q.Has("resource") {
		t.Errorf("codex authorize URL must not include resource param")
	}
}

func TestParseCodexIDTokenClaims(t *testing.T) {
	// Free personal account with no team org keeps personal account ID.
	personal := makeFakeJWT(map[string]any{
		"sub":   "auth0|u1",
		"email": "free@example.com",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-personal",
			"chatgpt_plan_type":  "free",
			"organizations": []map[string]any{
				{"id": "org-personal", "is_default": true, "role": "owner", "title": "Personal"},
			},
		},
	})
	info := parseCodexIDTokenClaims(personal)
	if info.Subject != "auth0|u1" || info.Email != "free@example.com" || info.WorkspaceID != "acct-personal" || info.PlanType != "free" {
		t.Fatalf("personal info = %+v", info)
	}

	// Free plan_type with non-default team org prefers team workspace (matches OmniRoute codex.ts).
	team := makeFakeJWT(map[string]any{
		"sub":   "auth0|u2",
		"email": "team@example.com",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-free",
			"chatgpt_plan_type":  "free",
			"organizations": []map[string]any{
				{"id": "org-default", "is_default": true, "role": "owner", "title": "Personal"},
				{"id": "org-team", "is_default": false, "role": "member", "title": "Acme Team"},
			},
		},
	})
	tInfo := parseCodexIDTokenClaims(team)
	if tInfo.WorkspaceID != "org-team" || tInfo.PlanType != "team" {
		t.Fatalf("team info = %+v", tInfo)
	}
}

func TestParseCodexQuotaSummary(t *testing.T) {
	// Swapped primary/secondary positions resolved by duration seconds, not slot index.
	body := []byte(`{
		"plan_type": "free",
		"rate_limit": {
			"allowed": true,
			"limit_reached": false,
			"primary_window": {"used_percent": 45.2, "limit_window_seconds": 604800},
			"secondary_window": {"used_percent": 12.0, "limit_window_seconds": 18000}
		}
	}`)
	summary, plan, reached := parseCodexQuotaSummary(body)
	if plan != "free" || reached || summary != "free • 5h 12% • 7d 45%" {
		t.Fatalf("got summary=%q plan=%q reached=%v", summary, plan, reached)
	}

	blocked := []byte(`{
		"plan_type": "free",
		"rate_limit": {
			"allowed": false,
			"limit_reached": true,
			"primary_window": {"used_percent": 100, "limit_window_seconds": 604800}
		}
	}`)
	summary, _, reached = parseCodexQuotaSummary(blocked)
	if !reached || !strings.Contains(summary, "7d 100%") || !strings.Contains(summary, "(limit)") {
		t.Fatalf("blocked summary=%q reached=%v", summary, reached)
	}
}

func TestFetchCodexModelIDs(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if !strings.Contains(r.URL.String(), "client_version="+codexClientVersion) {
				t.Errorf("missing client_version in %s", r.URL.String())
			}
			if r.Header.Get("originator") != codexOriginator || r.Header.Get("chatgpt-account-id") != "ws-1" || r.Header.Get("User-Agent") != codexUserAgent {
				t.Errorf("unexpected codex headers: %+v", r.Header)
			}
			body := `{"models":[
				{"slug":"gpt-5.5","visibility":"list","supported_in_api":true},
				{"slug":"hidden-one","visibility":"hide","supported_in_api":true},
				{"slug":"no-api","visibility":"list","supported_in_api":false},
				{"id":"gpt-5.5-low","visibility":"list"},
				{"slug":"gpt-5.5","visibility":"list"}
			]}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}
	ids, err := fetchCodexModelIDs(client, "tok", "ws-1")
	if err != nil {
		t.Fatalf("fetchCodexModelIDs error: %v", err)
	}
	if got := strings.Join(ids, ","); got != "gpt-5.5,gpt-5.5-low" {
		t.Fatalf("got %q, want %q", got, "gpt-5.5,gpt-5.5-low")
	}
}

func TestConvertOpenAIToCodexResponsesReq(t *testing.T) {
	b, err := convertOpenAIToCodexResponsesReq("gpt-5.5", map[string]any{
		"model":            "chatgpt/gpt-5.5",
		"temperature":      0.9,
		"max_tokens":       123,
		"truncation":       "auto",
		"background":       true,
		"reasoning_effort": "high",
		"messages": []any{
			map[string]any{"role": "system", "content": "Be terse."},
			map[string]any{"role": "user", "content": "Hello"},
		},
	})
	if err != nil {
		t.Fatalf("convert error: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out["instructions"] != codexDefaultInstructions || out["store"] != false || out["stream"] != true {
		t.Fatalf("unexpected codex envelope: %+v", out)
	}
	for _, banned := range []string{"temperature", "max_tokens", "max_output_tokens", "truncation", "background", "messages"} {
		if _, exists := out[banned]; exists {
			t.Errorf("field %q must be omitted from Codex request", banned)
		}
	}
	input := out["input"].([]any)
	first := input[0].(map[string]any)
	if first["role"] != "developer" || first["content"] != "Be terse." {
		t.Fatalf("expected system role converted to developer, got %+v", first)
	}
	reasoning := out["reasoning"].(map[string]any)
	if reasoning["effort"] != "high" {
		t.Fatalf("expected reasoning effort high, got %+v", reasoning)
	}
}

func TestDoCodexRefreshOmitsScopeAndClearsUnrecoverable(t *testing.T) {
	m := newTestManager()
	m.store.cfg.Accounts = []Account{
		{
			ID:           "cx-1",
			Provider:     ProviderChatGPT,
			AuthType:     AuthCodexOAuth,
			WorkspaceID:  "ws-1",
			Subject:      "sub-1",
			AccessToken:  "old-access",
			RefreshToken: "old-refresh",
			Enabled:      true,
		},
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", "old-refresh")
	form.Set("client_id", codexClientID)

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "scope=") {
				t.Errorf("refresh form must omit scope, got %s", string(raw))
			}
			return &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"error":"refresh_token_reused"}`)),
			}, nil
		}),
	}
	if _, err := m.doCodexRefresh(client, "cx-1", form); err == nil || !strings.Contains(err.Error(), "refresh_token_reused") {
		t.Fatalf("expected refresh_token_reused error, got %v", err)
	}
	acct := m.store.cfg.Accounts[0]
	if acct.AccessToken != "" || acct.RefreshToken != "" || acct.StatusText(time.Now().UnixMilli()) != "Re-auth needed" {
		t.Fatalf("expected tokens cleared and Re-auth needed, got %+v", acct)
	}
	if acct.WorkspaceID != "ws-1" || acct.Subject != "sub-1" {
		t.Fatalf("expected workspace/subject preserved for re-auth, got %+v", acct)
	}
}

func TestHandleChatCompletionsCodexRouting(t *testing.T) {
	m := newTestManager()
	m.store.cfg.Accounts = []Account{
		{
			ID:          "cx-1",
			Provider:    ProviderChatGPT,
			AuthType:    AuthCodexOAuth,
			Label:       "codex-free",
			WorkspaceID: "ws-free",
			AccessToken: "cx-tok",
			ExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
			Enabled:     true,
		},
	}
	m.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != codexResponsesURL {
				t.Errorf("URL = %q, want %q", r.URL.String(), codexResponsesURL)
			}
			if r.Header.Get("originator") != codexOriginator || r.Header.Get("chatgpt-account-id") != "ws-free" || r.Header.Get("Version") != codexClientVersion {
				t.Errorf("unexpected headers: %+v", r.Header)
			}
			sse := strings.Join([]string{
				`data: {"type":"response.output_text.delta","delta":"hello from codex"}`,
				`data: {"type":"response.completed"}`,
				"",
			}, "\n")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		}),
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"chatgpt/gpt-5.5","messages":[{"role":"user","content":"hi"}]}`))
	m.buildHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello from codex") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestParseCodexQuotaHeaders(t *testing.T) {
	h := make(http.Header)
	h.Set("x-codex-primary-used-percent", "18")
	h.Set("x-codex-primary-window-minutes", "300")
	h.Set("x-codex-secondary-used-percent", "100")
	h.Set("x-codex-secondary-window-minutes", "10080")
	sum, reached := parseCodexQuotaHeaders(h, "free")
	if !reached || sum != "free • 5h 18% • 7d 100% • (limit)" {
		t.Fatalf("got sum=%q reached=%v", sum, reached)
	}
}

func TestCodexPromptCacheKeyAndToolCalling(t *testing.T) {
	payload := map[string]any{
		"messages": []any{
			map[string]any{"role": "user", "content": "What is the weather?"},
			map[string]any{
				"role": "assistant",
				"tool_calls": []any{
					map[string]any{
						"id":   "call_1",
						"type": "function",
						"function": map[string]any{
							"name":      "get_weather",
							"arguments": `{"city":"Paris"}`,
						},
					},
				},
			},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": `{"temp":20}`},
		},
		"tools": []any{
			map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        "get_weather",
					"description": "Lookup weather",
					"parameters":  map[string]any{"type": "object"},
				},
			},
			map[string]any{"type": "web_search"},
		},
	}

	b1, k1, err := convertOpenAIToCodexResponsesReqWithKey("gpt-5.5", payload, "acct-1")
	if err != nil {
		t.Fatalf("convert error: %v", err)
	}
	_, k2, _ := convertOpenAIToCodexResponsesReqWithKey("gpt-5.5", payload, "acct-1")
	_, k3, _ := convertOpenAIToCodexResponsesReqWithKey("gpt-5.5", payload, "acct-2")
	if k1 == "" || k1 != k2 || k1 == k3 {
		t.Fatalf("unexpected cache keys: k1=%q k2=%q k3=%q", k1, k2, k3)
	}

	var out map[string]any
	if err := json.Unmarshal(b1, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out["prompt_cache_key"] != k1 {
		t.Fatalf("prompt_cache_key = %v, want %q", out["prompt_cache_key"], k1)
	}
	tools := out["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["type"] != "web_search" {
		t.Fatalf("unexpected server tools: %+v", tools)
	}
	input := out["input"].([]any)
	first := input[0].(map[string]any)
	if first["type"] != "additional_tools" || first["role"] != "developer" {
		t.Fatalf("expected additional_tools prepended, got %+v", first)
	}

	// Responses SSE/JSON function_call -> OpenAI tool_calls translation.
	toolSSE := strings.Join([]string{
		`data: {"type":"response.output_item.added","item":{"id":"fc_1","type":"function_call","call_id":"call_9","name":"get_weather","arguments":""}}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"city\":\"NYC\"}"}`,
		`data: {"type":"response.output_item.done","item":{"id":"fc_1","type":"function_call","call_id":"call_9","name":"get_weather","arguments":"{\"city\":\"NYC\"}"}}`,
		`data: {"type":"response.completed"}`,
		"",
	}, "\n")
	sseRec := httptest.NewRecorder()
	writeResponsesAsOpenAISSE(sseRec, strings.NewReader(toolSSE), "chatgpt/gpt-5.5")
	if !strings.Contains(sseRec.Body.String(), `"tool_calls"`) || !strings.Contains(sseRec.Body.String(), `"finish_reason":"tool_calls"`) {
		t.Fatalf("SSE tool_calls body = %s", sseRec.Body.String())
	}
	jsonRec := httptest.NewRecorder()
	if err := writeResponsesAsOpenAIJSON(jsonRec, strings.NewReader(toolSSE), "chatgpt/gpt-5.5"); err != nil {
		t.Fatalf("JSON tool_calls error: %v", err)
	}
	if !strings.Contains(jsonRec.Body.String(), `"call_9"`) || !strings.Contains(jsonRec.Body.String(), `"finish_reason":"tool_calls"`) {
		t.Fatalf("JSON tool_calls body = %s", jsonRec.Body.String())
	}
}

package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	codexClientID            = "app_EMoamEEZ73f0CkXaXp7hrann"
	codexAuthURL             = "https://auth.openai.com/oauth/authorize"
	codexTokenURL            = "https://auth.openai.com/oauth/token"
	codexScopes              = "openid profile email offline_access"
	codexResponsesURL        = "https://chatgpt.com/backend-api/codex/responses"
	codexModelsURL           = "https://chatgpt.com/backend-api/codex/models"
	codexUsageURL            = "https://chatgpt.com/backend-api/wham/usage"
	codexOriginator          = "codex_cli_rs"
	codexClientVersion       = "0.177.4"
	codexUserAgent           = "codex_cli_rs/0.177.4"
	codexDefaultInstructions = "You are a ChatGPT agent."
	codexCallbackPort        = 1455
	codexRedirectURI         = "http://localhost:1455/auth/callback"
	CodexUsageURL            = "https://chatgpt.com/codex/settings/usage"
)

var codexUnrecoverableRefreshCodes = map[string]bool{
	"refresh_token_reused": true,
	"invalid_grant":        true,
	"token_expired":        true,
	"invalid_token":        true,
}

type codexTokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        any    `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

type codexAuthClaim struct {
	ChatGPTAccountID string `json:"chatgpt_account_id"`
	ChatGPTPlanType  string `json:"chatgpt_plan_type"`
	ChatGPTUserID    string `json:"chatgpt_user_id"`
	UserID           string `json:"user_id"`
	Organizations    []struct {
		ID        string `json:"id"`
		IsDefault bool   `json:"is_default"`
		Role      string `json:"role"`
		Title     string `json:"title"`
	} `json:"organizations"`
}

type codexIdentityInfo struct {
	Subject     string
	Email       string
	WorkspaceID string
	PlanType    string
}

func useCodexResponses(meta ProviderMeta, authType AuthType) bool {
	return meta.ID == ProviderChatGPT && authType == AuthCodexOAuth
}

func setCodexHeaders(req *http.Request, bearerToken, workspaceID string) {
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	req.Header.Set("originator", codexOriginator)
	req.Header.Set("Version", codexClientVersion)
	req.Header.Set("User-Agent", codexUserAgent)
	if strings.TrimSpace(workspaceID) != "" {
		req.Header.Set("chatgpt-account-id", strings.TrimSpace(workspaceID))
	}
}

func parseCodexTokenErrorCode(tok codexTokenResp, body []byte) string {
	switch e := tok.Error.(type) {
	case string:
		if c := sanitizeOAuthErrorCode(e); c != "" {
			return c
		}
	case map[string]any:
		if c, ok := e["code"].(string); ok {
			if s := sanitizeOAuthErrorCode(c); s != "" {
				return s
			}
		}
	}
	return sanitizeOAuthErrorCode(extractAPIErrorCode(body))
}

// parseCodexIDTokenClaims decodes the OpenAI id_token JWT payload returned over TLS
// by the token endpoint to extract email, subject, workspace binding, and plan type.
// Workspace selection mirrors OmniRoute's src/lib/oauth/providers/codex.ts.
func parseCodexIDTokenClaims(rawJWT string) codexIdentityInfo {
	var info codexIdentityInfo
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return info
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return info
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(payloadBytes, &raw) != nil {
		return info
	}
	_ = json.Unmarshal(raw["sub"], &info.Subject)
	_ = json.Unmarshal(raw["email"], &info.Email)

	var authInfo codexAuthClaim
	if authRaw, ok := raw["https://api.openai.com/auth"]; ok {
		if json.Unmarshal(authRaw, &authInfo) == nil {
			info.WorkspaceID = strings.TrimSpace(authInfo.ChatGPTAccountID)
			info.PlanType = strings.ToLower(strings.TrimSpace(authInfo.ChatGPTPlanType))
			if !strings.Contains(info.PlanType, "team") && !strings.Contains(info.PlanType, "chatgptteam") {
				if info.PlanType == "" || info.PlanType == "free" {
					for _, org := range authInfo.Organizations {
						if org.IsDefault || strings.TrimSpace(org.ID) == "" {
							continue
						}
						title := strings.ToLower(org.Title)
						role := strings.ToLower(org.Role)
						if strings.Contains(title, "team") ||
							strings.Contains(title, "business") ||
							strings.Contains(title, "workspace") ||
							strings.Contains(title, "org") ||
							role == "admin" || role == "member" {
							info.WorkspaceID = strings.TrimSpace(org.ID)
							info.PlanType = "team"
							break
						}
					}
				}
			}
		}
	}
	return info
}

func buildCodexAuthURL(state, codeChallenge string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", codexClientID)
	q.Set("redirect_uri", codexRedirectURI)
	q.Set("scope", codexScopes)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	q.Set("id_token_add_organizations", "true")
	q.Set("codex_cli_simplified_flow", "true")
	q.Set("originator", codexOriginator)
	// prompt=login isolates each OAuth session so multiple ChatGPT/Codex accounts do not
	// invalidate each other's rotating refresh-token family on Auth0.
	q.Set("prompt", "login")
	q.Set("state", state)
	return codexAuthURL + "?" + q.Encode()
}

// StartCodexOAuth runs OmniRoute's Codex OAuth 2.0 + PKCE flow for ChatGPT Free/Plus/Pro/Team
// plans (with 5h + weekly quota) via http://localhost:1455/auth/callback.
func (m *Manager) StartCodexOAuth(reauthAcctID string, openBrowser func(string)) error {
	verifier, err := randomBase64URL(32)
	if err != nil {
		return err
	}
	state, err := randomBase64URL(32)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", codexCallbackPort))
	if err != nil {
		errMsg := fmt.Sprintf("Port %d is already in use (close Codex CLI/OmniRoute and retry).", codexCallbackPort)
		m.mu.Lock()
		m.oauthProvider = ProviderChatGPT
		m.oauthStatus = "OAuth error: " + errMsg
		m.mu.Unlock()
		m.pushLog("[ERROR] [ChatGPT Codex] " + errMsg)
		return fmt.Errorf("%s", errMsg)
	}

	cancelCh := make(chan struct{})
	m.mu.Lock()
	if m.oauthCancel != nil {
		m.oauthCancel()
	}
	m.oauthAttemptID++
	attemptID := m.oauthAttemptID
	closed := false
	m.oauthCancel = func() {
		if !closed {
			closed = true
			close(cancelCh)
			_ = ln.Close()
		}
	}
	m.oauthPending = true
	m.oauthProvider = ProviderChatGPT
	m.oauthStatus = "Waiting for Codex sign-in in browser..."
	m.mu.Unlock()
	m.pushLog(fmt.Sprintf("[INFO] [ChatGPT Codex] Starting browser sign-in on %s", codexRedirectURI))

	fullAuthURL := buildCodexAuthURL(state, pkceChallenge(verifier))
	doneCh := make(chan struct{}, 1)
	var handled atomic.Bool
	startedAt := time.Now()

	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !handled.CompareAndSwap(false, true) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>OpenWebUi — Codex</title></head>
<body style="background:#1e1e1a;color:#ecece6;font-family:'Segoe UI',system-ui,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0">
<div style="background:#24241f;border:1px solid #42423a;border-radius:12px;padding:32px 36px;text-align:center;max-width:440px">
<h2 style="color:#e1c05c;margin:0 0 10px">Already Processed</h2><p style="color:#d4d4ce;margin:0;font-size:14px">This callback was already used. Return to OpenWebUi or start a new sign-in.</p></div></body></html>`)
			return
		}

		qParams := r.URL.Query()
		gotState := qParams.Get("state")
		code := strings.TrimSpace(qParams.Get("code"))
		errCode := sanitizeOAuthErrorCode(qParams.Get("error"))
		elapsedMs := time.Since(startedAt).Milliseconds()
		errParam := ""

		// Always validate state and duplicate parameters before trusting any error or code.
		if len(qParams["state"]) != 1 || gotState != state {
			errParam = "invalid OAuth state parameter"
			m.pushLog("[ERROR] [ChatGPT Codex] State mismatch in callback.")
		} else if len(qParams["code"]) > 1 || len(qParams["error"]) > 1 {
			errParam = "duplicate callback parameters received"
			m.pushLog("[ERROR] [ChatGPT Codex] Duplicate callback parameters.")
		} else if qParams.Has("error") {
			if errCode == "access_denied" {
				errParam = "Access was denied. Start sign-in again to connect Codex."
			} else if errCode != "" {
				errParam = fmt.Sprintf("Authorization error (%s). Start sign-in again.", errCode)
			} else {
				errParam = "Authorization was not granted. Start sign-in again."
			}
			m.pushLog(fmt.Sprintf("[ERROR] [ChatGPT Codex] Authorization error (code=%s, elapsed=%dms).", errCode, elapsedMs))
			m.mu.Lock()
			if m.oauthAttemptID == attemptID {
				m.oauthProvider = ProviderChatGPT
				m.oauthStatus = "OAuth error: " + errParam
			}
			m.mu.Unlock()
		} else if code == "" {
			errParam = "authorization cancelled"
			m.mu.Lock()
			if m.oauthAttemptID == attemptID {
				m.oauthProvider = ProviderChatGPT
				m.oauthStatus = "OAuth error: " + errParam
			}
			m.mu.Unlock()
		} else if exErr := m.exchangeCodexCode(reauthAcctID, attemptID, code, verifier, elapsedMs); exErr != nil {
			errParam = exErr.Error()
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		heading := "Connected!"
		msg := "Codex sign-in complete. You can close this tab and return to OpenWebUi."
		color := "#6ab972"
		if errParam != "" {
			heading = "Authorization Failed"
			msg = html.EscapeString(errParam)
			color = "#e06056"
		}
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>OpenWebUi — Codex</title></head>
<body style="background:#1e1e1a;color:#ecece6;font-family:'Segoe UI',system-ui,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0">
<div style="background:#24241f;border:1px solid #42423a;border-radius:12px;padding:32px 36px;text-align:center;max-width:440px">
<h2 style="color:%s;margin:0 0 10px">%s</h2><p style="color:#d4d4ce;margin:0;font-size:14px">%s</p></div></body></html>`, color, heading, msg)

		select {
		case doneCh <- struct{}{}:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	if openBrowser != nil {
		openBrowser(fullAuthURL)
	}

	go func() {
		defer func() {
			_ = srv.Close()
			m.mu.Lock()
			if m.oauthAttemptID == attemptID {
				m.oauthPending = false
				m.oauthCancel = nil
			}
			m.mu.Unlock()
			m.notify()
		}()
		select {
		case <-doneCh:
		case <-cancelCh:
		case <-time.After(10 * time.Minute):
			m.mu.Lock()
			if m.oauthAttemptID == attemptID {
				m.oauthProvider = ProviderChatGPT
				m.oauthStatus = "OAuth sign-in timed out."
			}
			m.mu.Unlock()
			m.pushLog("[WARN] [ChatGPT Codex] Sign-in timed out.")
		}
	}()

	return nil
}

func (m *Manager) exchangeCodexCode(reauthAcctID string, attemptID uint64, code, verifier string, elapsedMs int64) error {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", codexClientID)
	form.Set("code", code)
	form.Set("redirect_uri", codexRedirectURI)
	form.Set("code_verifier", verifier)

	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodPost, codexTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		m.mu.Lock()
		if m.oauthAttemptID == attemptID {
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: Could not reach OpenAI to complete Codex sign-in."
		}
		m.mu.Unlock()
		m.pushLog("[ERROR] [ChatGPT Codex] Token exchange network error.")
		return fmt.Errorf("could not reach OpenAI to complete Codex sign-in")
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tok codexTokenResp
	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(body, &tok)
		errCode := parseCodexTokenErrorCode(tok, body)
		reqID := resp.Header.Get("x-request-id")
		if reqID == "" {
			reqID = "none"
		}
		uiMsg := fmt.Sprintf("Codex token exchange failed (HTTP %d). Start sign-in again.", resp.StatusCode)
		if errCode != "" {
			uiMsg = fmt.Sprintf("Codex token exchange failed (%s, HTTP %d). Start sign-in again.", errCode, resp.StatusCode)
		}
		m.mu.Lock()
		if m.oauthAttemptID == attemptID {
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: " + uiMsg
		}
		m.mu.Unlock()
		m.pushLog(fmt.Sprintf("[ERROR] [ChatGPT Codex] Token exchange failed (HTTP %d, code=%s, req=%s, elapsed=%dms)", resp.StatusCode, errCode, reqID, elapsedMs))
		return fmt.Errorf("%s", uiMsg)
	}

	if err := json.Unmarshal(body, &tok); err != nil ||
		strings.TrimSpace(tok.AccessToken) == "" ||
		(tok.ExpiresIn < 0 || tok.ExpiresIn > chatgptMaxTokenTTLSec) {
		m.mu.Lock()
		if m.oauthAttemptID == attemptID {
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: OpenAI returned an invalid Codex token response."
		}
		m.mu.Unlock()
		m.pushLog("[ERROR] [ChatGPT Codex] Token exchange returned invalid token payload.")
		return fmt.Errorf("OpenAI returned an invalid Codex token response")
	}

	idInfo := parseCodexIDTokenClaims(tok.IDToken)
	label := idInfo.Email
	if label == "" {
		label = fmt.Sprintf("Codex %d", time.Now().Unix()%1000)
	}
	expiresIn := tok.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	expiresAtMs := time.Now().UnixMilli() + expiresIn*1000

	var acctID string
	m.mu.Lock()
	updated := false
	for i := range m.store.cfg.Accounts {
		a := &m.store.cfg.Accounts[i]
		match := (reauthAcctID != "" && a.ID == reauthAcctID) ||
			(reauthAcctID == "" && a.Provider == ProviderChatGPT && a.EffectiveAuthType() == AuthCodexOAuth &&
				((idInfo.Subject != "" && a.Subject == idInfo.Subject && a.WorkspaceID == idInfo.WorkspaceID) ||
					(idInfo.Subject == "" && idInfo.Email != "" && a.Email == idInfo.Email && a.WorkspaceID == idInfo.WorkspaceID)))
		if match {
			a.Label = label
			a.Email = idInfo.Email
			a.Subject = idInfo.Subject
			a.WorkspaceID = idInfo.WorkspaceID
			a.PlanType = idInfo.PlanType
			a.AccessToken = tok.AccessToken
			if tok.RefreshToken != "" {
				a.RefreshToken = tok.RefreshToken
			}
			if tok.IDToken != "" {
				a.IDToken = tok.IDToken
			}
			a.ExpiresAtMs = expiresAtMs
			a.Enabled = true
			a.CooldownUntilMs = 0
			a.ConsecutiveFails = 0
			a.LastError = ""
			acctID = a.ID
			updated = true
			break
		}
	}
	if !updated {
		acctID = fmt.Sprintf("chatgpt-codex-%d", time.Now().UnixNano())
		m.store.cfg.Accounts = append(m.store.cfg.Accounts, Account{
			ID:           acctID,
			Provider:     ProviderChatGPT,
			AuthType:     AuthCodexOAuth,
			Label:        label,
			Email:        idInfo.Email,
			Subject:      idInfo.Subject,
			WorkspaceID:  idInfo.WorkspaceID,
			PlanType:     idInfo.PlanType,
			AccessToken:  tok.AccessToken,
			RefreshToken: tok.RefreshToken,
			IDToken:      tok.IDToken,
			ExpiresAtMs:  expiresAtMs,
			Enabled:      true,
		})
	}
	cfg := m.store.cfg
	if m.oauthAttemptID == attemptID {
		m.oauthProvider = ProviderChatGPT
		planTxt := ""
		if idInfo.PlanType != "" {
			planTxt = " (" + idInfo.PlanType + ")"
		}
		m.oauthStatus = "Connected " + label + planTxt + "!"
		m.statusMsg = fmt.Sprintf("Connected Codex account '%s'%s.", label, planTxt)
	}
	m.mu.Unlock()
	cfg.save()

	m.pushLog(fmt.Sprintf("[OK] [ChatGPT Codex] Connected '%s' (plan=%s).", label, idInfo.PlanType))
	m.ProbeAll(ProviderChatGPT)
	return nil
}

func (m *Manager) refreshCodexOAuthToken(acct Account) (string, error) {
	lock := m.refreshLockFor(acct.ID)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	var cur *Account
	for i := range m.store.cfg.Accounts {
		if m.store.cfg.Accounts[i].ID == acct.ID {
			cp := m.store.cfg.Accounts[i]
			cur = &cp
			break
		}
	}
	m.mu.Unlock()
	if cur == nil {
		return "", fmt.Errorf("account not found")
	}
	nowMs := time.Now().UnixMilli()
	if cur.AccessToken != "" && (cur.ExpiresAtMs == 0 || nowMs < cur.ExpiresAtMs-60_000) {
		return cur.AccessToken, nil
	}
	if cur.RefreshToken == "" {
		return "", fmt.Errorf("Codex session expired — click Re-auth to sign in again")
	}

	// Intentionally omit `scope` on refresh (matches OmniRoute tokenRefresh/providers/codex.ts):
	// Auth0 treats scope on refresh_token as a re-scope, risking sibling token invalidation.
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", cur.RefreshToken)
	form.Set("client_id", codexClientID)

	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return m.doCodexRefresh(client, cur.ID, form)
}

func (m *Manager) doCodexRefresh(client *http.Client, acctID string, form url.Values) (string, error) {
	req, err := http.NewRequest(http.MethodPost, codexTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Codex token refresh temporarily unavailable")
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tok codexTokenResp
	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(body, &tok)
		errCode := parseCodexTokenErrorCode(tok, body)
		if codexUnrecoverableRefreshCodes[errCode] || resp.StatusCode == http.StatusUnauthorized {
			m.mu.Lock()
			for i := range m.store.cfg.Accounts {
				if m.store.cfg.Accounts[i].ID == acctID {
					m.store.cfg.Accounts[i].AccessToken = ""
					m.store.cfg.Accounts[i].RefreshToken = ""
					m.store.cfg.Accounts[i].ExpiresAtMs = 0
					break
				}
			}
			cfg := m.store.cfg
			m.mu.Unlock()
			cfg.save()
			if errCode == "" {
				errCode = "unauthorized"
			}
			return "", fmt.Errorf("Codex session expired (%s) — click Re-auth to sign in again", errCode)
		}
		return "", fmt.Errorf("Codex token refresh temporarily unavailable (HTTP %d)", resp.StatusCode)
	}

	if err := json.Unmarshal(body, &tok); err != nil ||
		strings.TrimSpace(tok.AccessToken) == "" ||
		tok.ExpiresIn < 0 || tok.ExpiresIn > chatgptMaxTokenTTLSec {
		return "", fmt.Errorf("Codex token refresh returned an invalid response")
	}
	expiresIn := tok.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	idInfo := parseCodexIDTokenClaims(tok.IDToken)

	m.mu.Lock()
	for i := range m.store.cfg.Accounts {
		if m.store.cfg.Accounts[i].ID == acctID {
			m.store.cfg.Accounts[i].AccessToken = tok.AccessToken
			m.store.cfg.Accounts[i].ExpiresAtMs = time.Now().UnixMilli() + expiresIn*1000
			if tok.RefreshToken != "" {
				m.store.cfg.Accounts[i].RefreshToken = tok.RefreshToken
			}
			if tok.IDToken != "" {
				m.store.cfg.Accounts[i].IDToken = tok.IDToken
			}
			if idInfo.WorkspaceID != "" {
				m.store.cfg.Accounts[i].WorkspaceID = idInfo.WorkspaceID
			}
			if idInfo.PlanType != "" {
				m.store.cfg.Accounts[i].PlanType = idInfo.PlanType
			}
			break
		}
	}
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	return tok.AccessToken, nil
}

func fetchCodexModelIDs(client *http.Client, bearerToken, workspaceID string) ([]string, error) {
	u := codexModelsURL + "?client_version=" + url.QueryEscape(codexClientVersion)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	setCodexHeaders(req, bearerToken, workspaceID)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", formatHTTPError(resp.StatusCode, body))
	}

	var parsed struct {
		Models []struct {
			Slug           string `json:"slug"`
			ID             string `json:"id"`
			Visibility     string `json:"visibility"`
			SupportedInAPI *bool  `json:"supported_in_api"`
		} `json:"models"`
		Data []struct {
			ID             string `json:"id"`
			Slug           string `json:"slug"`
			Visibility     string `json:"visibility"`
			SupportedInAPI *bool  `json:"supported_in_api"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var ids []string
	add := func(slug, id, vis string, supported *bool) {
		if supported != nil && !*supported {
			return
		}
		v := strings.ToLower(strings.TrimSpace(vis))
		if v == "hide" || v == "hidden" || v == "none" {
			return
		}
		modelID := strings.TrimSpace(slug)
		if modelID == "" {
			modelID = strings.TrimSpace(id)
		}
		if modelID == "" || seen[modelID] {
			return
		}
		seen[modelID] = true
		ids = append(ids, modelID)
	}
	for _, m := range parsed.Models {
		add(m.Slug, m.ID, m.Visibility, m.SupportedInAPI)
	}
	if len(ids) == 0 && len(parsed.Models) == 0 {
		for _, m := range parsed.Data {
			add(m.Slug, m.ID, m.Visibility, m.SupportedInAPI)
		}
	}
	return ids, nil
}

type codexUsageWindow struct {
	UsedPercent        *float64 `json:"used_percent"`
	LimitWindowSeconds int64    `json:"limit_window_seconds"`
	WindowSeconds      int64    `json:"window_seconds"`
}

func parseCodexQuotaSummary(body []byte) (string, string, bool) {
	var parsed struct {
		PlanType  string `json:"plan_type"`
		RateLimit struct {
			Allowed         *bool             `json:"allowed"`
			LimitReached    bool              `json:"limit_reached"`
			PrimaryWindow   *codexUsageWindow `json:"primary_window"`
			SecondaryWindow *codexUsageWindow `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return "", "", false
	}
	plan := strings.ToLower(strings.TrimSpace(parsed.PlanType))
	limitReached := parsed.RateLimit.LimitReached || (parsed.RateLimit.Allowed != nil && !*parsed.RateLimit.Allowed)

	var parts []string
	if plan != "" {
		parts = append(parts, plan)
	}
	var sessionPct, weeklyPct string
	for _, w := range []*codexUsageWindow{parsed.RateLimit.PrimaryWindow, parsed.RateLimit.SecondaryWindow} {
		if w == nil || w.UsedPercent == nil {
			continue
		}
		sec := w.LimitWindowSeconds
		if sec == 0 {
			sec = w.WindowSeconds
		}
		pct := fmt.Sprintf("%.0f%%", *w.UsedPercent)
		switch sec {
		case 18000:
			sessionPct = "5h " + pct
		case 604800:
			weeklyPct = "7d " + pct
		default:
			if weeklyPct == "" {
				weeklyPct = pct
			}
		}
	}
	if sessionPct != "" {
		parts = append(parts, sessionPct)
	}
	if weeklyPct != "" {
		parts = append(parts, weeklyPct)
	}
	if limitReached {
		parts = append(parts, "(limit)")
	}
	return strings.Join(parts, " • "), plan, limitReached
}

func fetchCodexQuotaSummary(client *http.Client, bearerToken, workspaceID string) (string, string, bool, error) {
	req, err := http.NewRequest(http.MethodGet, codexUsageURL, nil)
	if err != nil {
		return "", "", false, err
	}
	setCodexHeaders(req, bearerToken, workspaceID)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", "", false, fmt.Errorf("%s", formatHTTPError(resp.StatusCode, body))
	}
	summary, plan, reached := parseCodexQuotaSummary(body)
	return summary, plan, reached, nil
}

// parseCodexQuotaHeaders extracts Codex 5h/weekly usage percentages from response headers
// (x-codex-primary-used-percent / x-codex-secondary-used-percent) with zero extra requests.
func parseCodexQuotaHeaders(h http.Header, planType string) (string, bool) {
	var sessionPct, weeklyPct string
	reached := false
	for _, slot := range []string{"primary", "secondary"} {
		pctStr := strings.TrimSpace(h.Get("x-codex-" + slot + "-used-percent"))
		if pctStr == "" {
			continue
		}
		pct, err := strconv.ParseFloat(pctStr, 64)
		if err != nil || pct < 0 || pct > 100 {
			continue
		}
		if pct >= 100 {
			reached = true
		}
		minStr := strings.TrimSpace(h.Get("x-codex-" + slot + "-window-minutes"))
		mins, _ := strconv.Atoi(minStr)
		label := fmt.Sprintf("%.0f%%", pct)
		switch mins {
		case 300:
			sessionPct = "5h " + label
		case 10080:
			weeklyPct = "7d " + label
		default:
			if weeklyPct == "" {
				weeklyPct = label
			}
		}
	}
	if sessionPct == "" && weeklyPct == "" {
		return "", false
	}
	var parts []string
	if p := strings.ToLower(strings.TrimSpace(planType)); p != "" {
		parts = append(parts, p)
	}
	if sessionPct != "" {
		parts = append(parts, sessionPct)
	}
	if weeklyPct != "" {
		parts = append(parts, weeklyPct)
	}
	if reached {
		parts = append(parts, "(limit)")
	}
	return strings.Join(parts, " • "), reached
}

func deriveCodexPromptCacheKey(acctID string, input []map[string]any) string {
	for _, item := range input {
		if item["type"] == "additional_tools" {
			continue
		}
		role, _ := item["role"].(string)
		if role != "user" && role != "developer" {
			continue
		}
		b, err := json.Marshal(item)
		if err != nil {
			continue
		}
		sum := sha256.Sum256([]byte(acctID + "\n" + string(b)))
		return "owu-" + hex.EncodeToString(sum[:16])
	}
	return ""
}

func normalizeCodexTools(rawTools any) (clientTools []map[string]any, serverTools []map[string]any) {
	list, ok := rawTools.([]any)
	if !ok {
		return nil, nil
	}
	for _, item := range list {
		tm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tType, _ := tm["type"].(string)
		switch tType {
		case "function":
			if fn, ok := tm["function"].(map[string]any); ok {
				name, _ := fn["name"].(string)
				if strings.TrimSpace(name) == "" {
					continue
				}
				flat := map[string]any{"type": "function", "name": name}
				if desc, ok := fn["description"].(string); ok && desc != "" {
					flat["description"] = desc
				}
				if params, ok := fn["parameters"]; ok {
					flat["parameters"] = params
				}
				if strict, ok := fn["strict"].(bool); ok {
					flat["strict"] = strict
				} else {
					flat["strict"] = false
				}
				clientTools = append(clientTools, flat)
			} else if name, _ := tm["name"].(string); strings.TrimSpace(name) != "" {
				clientTools = append(clientTools, tm)
			}
		case "custom":
			clientTools = append(clientTools, tm)
		case "web_search", "web_search_preview":
			serverTools = append(serverTools, tm)
		}
	}
	return clientTools, serverTools
}

func convertOpenAIToCodexResponsesReq(modelID string, payload map[string]any) ([]byte, error) {
	b, _, err := convertOpenAIToCodexResponsesReqWithKey(modelID, payload, "")
	return b, err
}

func convertOpenAIToCodexResponsesReqWithKey(modelID string, payload map[string]any, acctID string) ([]byte, string, error) {
	rawMsgs, _ := payload["messages"].([]any)
	var input []map[string]any

	for _, rm := range rawMsgs {
		msg, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "tool" {
			callID, _ := msg["tool_call_id"].(string)
			if strings.TrimSpace(callID) != "" {
				outStr, _ := msg["content"].(string)
				input = append(input, map[string]any{
					"type":    "function_call_output",
					"call_id": callID,
					"output":  outStr,
				})
			}
			continue
		}
		if role == "system" {
			role = "developer"
		} else if role != "developer" && role != "assistant" {
			role = "user"
		}

		switch c := msg["content"].(type) {
		case string:
			if c != "" {
				input = append(input, map[string]any{"role": role, "content": c})
			}
		case []any:
			var parts []map[string]any
			for _, item := range c {
				pm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				switch pm["type"] {
				case "text":
					if txt, ok := pm["text"].(string); ok && txt != "" {
						pType := "input_text"
						if role == "assistant" {
							pType = "output_text"
						}
						parts = append(parts, map[string]any{"type": pType, "text": txt})
					}
				case "image_url":
					if imgObj, ok := pm["image_url"].(map[string]any); ok {
						if u, ok := imgObj["url"].(string); ok && u != "" {
							parts = append(parts, map[string]any{"type": "input_image", "image_url": u})
						}
					}
				}
			}
			if len(parts) > 0 {
				input = append(input, map[string]any{"role": role, "content": parts})
			}
		}

		if role == "assistant" {
			if tcs, ok := msg["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					tcm, ok := tc.(map[string]any)
					if !ok {
						continue
					}
					fn, _ := tcm["function"].(map[string]any)
					name, _ := fn["name"].(string)
					if strings.TrimSpace(name) == "" {
						continue
					}
					callID, _ := tcm["id"].(string)
					args, _ := fn["arguments"].(string)
					input = append(input, map[string]any{
						"type":      "function_call",
						"call_id":   callID,
						"name":      name,
						"arguments": args,
					})
				}
			}
		}
	}
	if len(input) == 0 {
		return nil, "", fmt.Errorf("no messages provided")
	}

	// Derive stable prompt_cache_key before prepending additional_tools (matches OmniRoute).
	cacheKey, _ := payload["prompt_cache_key"].(string)
	cacheKey = strings.TrimSpace(cacheKey)
	if cacheKey == "" && acctID != "" {
		cacheKey = deriveCodexPromptCacheKey(acctID, input)
	}

	clientTools, serverTools := normalizeCodexTools(payload["tools"])
	if len(clientTools) > 0 {
		input = append([]map[string]any{{
			"type":  "additional_tools",
			"role":  "developer",
			"tools": clientTools,
		}}, input...)
	}

	// Matches OmniRoute executors/codex.ts: store=false, stream=true, neutral default
	// instructions, and unsupported fields (max_tokens, temperature, top_p, truncation,
	// background, messages, prompt) omitted.
	reqBody := map[string]any{
		"model":        modelID,
		"instructions": codexDefaultInstructions,
		"input":        input,
		"store":        false,
		"stream":       true,
	}
	if len(serverTools) > 0 {
		reqBody["tools"] = serverTools
	}
	if cacheKey != "" {
		reqBody["prompt_cache_key"] = cacheKey
	}
	if eff, ok := payload["reasoning_effort"].(string); ok && strings.TrimSpace(eff) != "" {
		reqBody["reasoning"] = map[string]any{"effort": strings.TrimSpace(eff)}
	}
	b, err := json.Marshal(reqBody)
	return b, cacheKey, err
}

func doCodexResponsesChat(ctx context.Context, client *http.Client, bearerToken, acctID, workspaceID, modelID string, payload map[string]any) (*http.Response, error) {
	body, cacheKey, err := convertOpenAIToCodexResponsesReqWithKey(modelID, payload, acctID)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, codexResponsesURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	setCodexHeaders(req, bearerToken, workspaceID)
	if cacheKey != "" {
		req.Header.Set("session_id", cacheKey)
		req.Header.Set("session-id", cacheKey)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	return client.Do(req)
}

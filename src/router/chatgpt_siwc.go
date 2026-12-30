package router

import (
	"bufio"
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

const (
	chatgptIssuer          = "https://auth.openai.com"
	chatgptAuthURL         = "https://auth.openai.com/api/accounts/authorize"
	chatgptTokenURL        = "https://auth.openai.com/api/accounts/oauth/token"
	chatgptUserInfoURL     = "https://auth.openai.com/api/accounts/oauth/userinfo"
	chatgptJWKSURL         = "https://auth.openai.com/.well-known/jwks.json"
	chatgptResource        = "https://api.openai.com/v1"
	chatgptResponsesURL    = "https://api.openai.com/v1/responses"
	chatgptModelsURL       = "https://api.openai.com/v1/models"
	chatgptPlanScope       = "chatgpt.tokens.use.direct"
	chatgptScopes          = "openid profile email offline_access resource.invoke " + chatgptPlanScope
	chatgptDynamicClientID = "dynamic_agent_client"
	chatgptAgentNameHint   = "OpenWebUi"
	chatgptMaxTokenTTLSec  = 365 * 24 * 60 * 60
	ChatGPTUsageURL        = "https://chatgpt.com/settings/usage"
)

const (
	chatgptCodeUsageLimit     = "subscription_sharing_usage_limit_exceeded"
	chatgptCodeUsageUnavail   = "subscription_sharing_usage_unavailable"
	chatgptCodeUserNotElig    = "subscription_sharing_user_not_eligible"
	chatgptCodeRouteNotSupp   = "subscription_sharing_route_not_supported"
	chatgptCodeUnsupportedCap = "subscription_sharing_unsupported_capability"
	chatgptCodeInvalidUser    = "subscription_sharing_invalid_user"
	chatgptCodeScopeNotAuth   = "chatpass_v2_scope_not_authorized"
	chatgptCodeInvalidAuthCtx = "chatpass_v2_invalid_authorization_context"
)

var chatgptUnrecoverableRefreshCodes = map[string]bool{
	"invalid_grant":             true,
	"invalid_refresh_token":     true,
	"token_expired":             true,
	"refresh_token_expired":     true,
	"refresh_token_invalidated": true,
	"refresh_token_reused":      true,
	"invalid_client":            true,
}

type chatGPTTokenResp struct {
	AccessToken       string `json:"access_token"`
	RefreshToken      string `json:"refresh_token"`
	IDToken           string `json:"id_token"`
	TokenType         string `json:"token_type"`
	Scope             string `json:"scope"`
	ExpiresIn         int64  `json:"expires_in"`
	EarliestRefreshAt any    `json:"earliest_refresh_at"`
	Error             string `json:"error"`
	ErrorDesc         string `json:"error_description"`
}

func parseEarliestRefreshMs(v any) int64 {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int64(x) * 1000
		}
	case int64:
		if x > 0 {
			return x * 1000
		}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli()
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func extractAPIErrorCode(body []byte) string {
	var obj struct {
		Error struct {
			Code any    `json:"code"`
			Type string `json:"type"`
		} `json:"error"`
		Code any `json:"code"`
	}
	if json.Unmarshal(body, &obj) != nil {
		return ""
	}
	if s, ok := obj.Error.Code.(string); ok && s != "" {
		return strings.ToLower(strings.TrimSpace(s))
	}
	if s, ok := obj.Code.(string); ok && s != "" {
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}

func formatChatGPTErrorMessage(code, msg string) string {
	switch code {
	case chatgptCodeUsageLimit:
		return "ChatGPT Subscription Sharing usage limit reached. Check " + ChatGPTUsageURL
	case chatgptCodeUserNotElig:
		return "ChatGPT plan usage is unavailable for this account or workspace."
	case chatgptCodeRouteNotSupp:
		return "ChatGPT plan usage does not support this API route."
	case chatgptCodeScopeNotAuth, chatgptCodeInvalidAuthCtx:
		return "ChatGPT plan usage permission is not authorized. Click Re-auth and enable plan usage."
	case chatgptCodeInvalidUser:
		return "ChatGPT session could not be validated. Click Re-auth to sign in again."
	case chatgptCodeUsageUnavail:
		return "ChatGPT usage service is temporarily unavailable. Try again shortly."
	case chatgptCodeUnsupportedCap:
		if msg != "" {
			return "Unsupported ChatGPT request capability: " + msg
		}
		return "Unsupported ChatGPT request capability."
	}
	if strings.Contains(strings.ToLower(msg), "subscription sharing usage limit") {
		return "ChatGPT Subscription Sharing usage limit reached. Check " + ChatGPTUsageURL
	}
	return msg
}

func isValidOAuthErrorCode(code string) bool {
	if code == "" || len(code) > 64 {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func sanitizeOAuthErrorCode(code string) string {
	c := strings.ToLower(strings.TrimSpace(code))
	if isValidOAuthErrorCode(c) {
		return c
	}
	return ""
}

type jwksDoc struct {
	Keys []struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Alg string `json:"alg"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

type idTokenClaims struct {
	Iss   string `json:"iss"`
	Sub   string `json:"sub"`
	Aud   any    `json:"aud"`
	Exp   int64  `json:"exp"`
	Iat   int64  `json:"iat"`
	Nonce string `json:"nonce"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

func useChatGPTResponses(meta ProviderMeta, authType AuthType) bool {
	return meta.ID == ProviderChatGPT && authType == AuthChatGPTSIWC
}

func hasScope(scopeStr, want string) bool {
	for _, s := range strings.Fields(scopeStr) {
		if s == want {
			return true
		}
	}
	return false
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("urn:uuid:%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// GetOrCreateChatGPTHostID returns the persisted opaque ext_agent_host_id for this installation.
func (m *Manager) GetOrCreateChatGPTHostID() string {
	m.mu.Lock()
	id := m.store.cfg.ChatGPTHostID
	if id != "" {
		m.mu.Unlock()
		return id
	}
	gen, err := newUUIDv4()
	if err != nil {
		m.mu.Unlock()
		return ""
	}
	m.store.cfg.ChatGPTHostID = gen
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	return gen
}

func audContains(aud any, target string) bool {
	switch v := aud.(type) {
	case string:
		return v == target
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == target {
				return true
			}
		}
	}
	return false
}

func verifyOpenAIIDToken(client *http.Client, rawJWT, expectedClientID, expectedNonce string) (*idTokenClaims, error) {
	return verifyOpenAIIDTokenWithURL(client, chatgptJWKSURL, rawJWT, expectedClientID, expectedNonce)
}

func verifyOpenAIIDTokenWithURL(client *http.Client, jwksURL, rawJWT, expectedClientID, expectedNonce string) (*idTokenClaims, error) {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("malformed id_token")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("invalid id_token header")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return nil, fmt.Errorf("invalid id_token header JSON")
	}
	if hdr.Alg != "RS256" {
		return nil, fmt.Errorf("unsupported id_token alg: %s", hdr.Alg)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("invalid id_token signature")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("invalid id_token payload")
	}

	req, err := http.NewRequest(http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch JWKS failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch JWKS failed: HTTP %d", resp.StatusCode)
	}
	var jwks jwksDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&jwks); err != nil {
		return nil, fmt.Errorf("decode JWKS failed: %w", err)
	}

	var pub *rsa.PublicKey
	for _, k := range jwks.Keys {
		if k.Kty != "RSA" {
			continue
		}
		if k.Alg != "" && k.Alg != "RS256" {
			continue
		}
		if hdr.Kid != "" && k.Kid != hdr.Kid {
			continue
		}
		nb, errN := base64.RawURLEncoding.DecodeString(k.N)
		eb, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil || len(nb) == 0 || len(eb) == 0 {
			continue
		}
		eVal := 0
		for _, b := range eb {
			eVal = (eVal << 8) | int(b)
		}
		if eVal <= 1 || eVal%2 == 0 {
			continue
		}
		pub = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: eVal}
		break
	}
	if pub == nil {
		return nil, fmt.Errorf("matching signing key not found in OpenAI JWKS")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return nil, fmt.Errorf("id_token signature verification failed")
	}

	var claims idTokenClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, fmt.Errorf("invalid id_token claims")
	}
	if claims.Iss != chatgptIssuer {
		return nil, fmt.Errorf("unexpected id_token issuer: %s", claims.Iss)
	}
	if claims.Sub == "" {
		return nil, fmt.Errorf("id_token missing subject")
	}
	if expectedClientID != "" && !audContains(claims.Aud, expectedClientID) {
		return nil, fmt.Errorf("id_token audience mismatch")
	}
	now := time.Now().Unix()
	if claims.Exp <= now-30 {
		return nil, fmt.Errorf("id_token is expired")
	}
	if claims.Iat > now+60 {
		return nil, fmt.Errorf("id_token issued in the future")
	}
	if expectedNonce != "" && claims.Nonce != expectedNonce {
		return nil, fmt.Errorf("id_token nonce mismatch")
	}
	return &claims, nil
}

func isValidIssuedClientID(id string) bool {
	if !strings.HasPrefix(id, "oaiapp_") || len(id) <= len("oaiapp_") || len(id) > 200 {
		return false
	}
	for i := len("oaiapp_"); i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func buildChatGPTTokenForm(issuedClientID, redirectURI, code, verifier string) url.Values {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", issuedClientID)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	form.Set("resource", chatgptResource)
	return form
}

// StartChatGPTSIWC starts the official Sign in with ChatGPT (dynamic agent client + PKCE) flow.
// No Client ID or Client Secret is required from the user.
// If reauthAcctID is non-empty, it reauthorizes that account using its saved issued client_id.
func (m *Manager) StartChatGPTSIWC(reauthAcctID string, openBrowser func(string)) error {
	hostID := m.GetOrCreateChatGPTHostID()
	if hostID == "" {
		return fmt.Errorf("failed to create persistent host identifier")
	}

	clientID := chatgptDynamicClientID
	isDynamic := true
	retryingIssued := false
	var idTokenHint, loginHint, expectedSubject string
	needsPlanConsent := false

	if reauthAcctID != "" {
		m.mu.Lock()
		found := false
		for _, a := range m.store.cfg.Accounts {
			if a.ID == reauthAcctID && a.Provider == ProviderChatGPT {
				if isValidIssuedClientID(a.ClientID) {
					clientID = a.ClientID
					isDynamic = false
					idTokenHint = a.IDToken
					loginHint = a.Email
					expectedSubject = a.Subject
					needsPlanConsent = !hasScope(a.Scopes, chatgptPlanScope)
					found = true
				}
				break
			}
		}
		m.mu.Unlock()
		if !found {
			err := fmt.Errorf("saved ChatGPT registration not found — remove and sign in again")
			m.mu.Lock()
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: " + err.Error()
			m.mu.Unlock()
			m.pushLog("[ERROR] [ChatGPT SIWC] " + err.Error())
			return err
		}
	} else {
		// Per OpenAI SIWC docs: if a dynamic-registration code exchange returns invalid_grant,
		// discard that code and retry authorization with the issued oaiapp_ client_id retained
		// (omitting agent_name_hint).
		m.mu.Lock()
		if isValidIssuedClientID(m.pendingChatGPTClientID) {
			clientID = m.pendingChatGPTClientID
			isDynamic = false
			retryingIssued = true
		}
		m.mu.Unlock()
	}

	verifier, err := randomBase64URL(32)
	if err != nil {
		return err
	}
	state, err := randomBase64URL(16)
	if err != nil {
		return err
	}
	nonce, err := randomBase64URL(16)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:1455")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/auth/callback", port)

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
	m.oauthStatus = "Waiting for Sign in with ChatGPT in browser..."
	m.mu.Unlock()
	modeTag := "dynamic"
	if retryingIssued {
		modeTag = "retained_client"
	} else if !isDynamic {
		modeTag = "reauth"
	}
	m.pushLog(fmt.Sprintf("[INFO] [ChatGPT SIWC] Starting Sign in with ChatGPT on %s (mode=%s)", redirectURI, modeTag))

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", chatgptScopes)
	q.Set("resource", chatgptResource)
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("ext_agent_host_id", hostID)
	if isDynamic {
		q.Set("agent_name_hint", chatgptAgentNameHint)
	} else {
		// Returning sign-in: never log the full URL because it may include id_token_hint.
		if idTokenHint != "" {
			q.Set("id_token_hint", idTokenHint)
		}
		if loginHint != "" {
			q.Set("login_hint", loginHint)
		}
		// Only prompt for consent when explicitly reauthorizing to enable plan usage.
		if needsPlanConsent {
			q.Set("prompt", "consent")
		}
	}
	fullAuthURL := chatgptAuthURL + "?" + q.Encode()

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
			_, _ = fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>OpenWebUi — ChatGPT</title></head>
<body style="background:#1e1e1a;color:#ecece6;font-family:'Segoe UI',system-ui,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0">
<div style="background:#24241f;border:1px solid #42423a;border-radius:12px;padding:32px 36px;text-align:center;max-width:440px">
<h2 style="color:#e1c05c;margin:0 0 10px">Already Processed</h2><p style="color:#d4d4ce;margin:0;font-size:14px">This callback was already used. Return to OpenWebUi or start a new sign-in.</p></div></body></html>`)
			return
		}

		qParams := r.URL.Query()
		gotState := qParams.Get("state")
		code := strings.TrimSpace(qParams.Get("code"))
		errCode := sanitizeOAuthErrorCode(qParams.Get("error"))
		issuedCID := strings.TrimSpace(qParams.Get("client_id"))
		gotScope := strings.TrimSpace(qParams.Get("scope"))
		elapsedMs := time.Since(startedAt).Milliseconds()
		errParam := ""

		// Always validate state and duplicate parameters before trusting any error or code.
		if len(qParams["state"]) != 1 || gotState != state {
			errParam = "invalid OAuth state parameter"
			m.pushLog("[ERROR] [ChatGPT SIWC] State mismatch in callback.")
		} else if len(qParams["code"]) > 1 || len(qParams["client_id"]) > 1 || len(qParams["error"]) > 1 {
			errParam = "duplicate callback parameters received"
			m.pushLog("[ERROR] [ChatGPT SIWC] Duplicate callback parameters.")
		} else if qParams.Has("error") {
			if errCode == "access_denied" {
				errParam = "Access was denied. Start sign-in again and allow ChatGPT plan usage."
			} else if errCode != "" {
				errParam = fmt.Sprintf("Authorization error (%s). Start sign-in again.", errCode)
			} else {
				errParam = "Authorization was not granted. Start sign-in again."
			}
			m.pushLog(fmt.Sprintf("[ERROR] [ChatGPT SIWC] Authorization error (code=%s, elapsed=%dms).", errCode, elapsedMs))
			if errCode == "invalid_client" && retryingIssued {
				m.mu.Lock()
				m.pendingChatGPTClientID = ""
				m.mu.Unlock()
			}
			m.mu.Lock()
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: " + errParam
			m.mu.Unlock()
		} else if code == "" {
			errParam = "authorization cancelled"
			m.mu.Lock()
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: " + errParam
			m.mu.Unlock()
		} else {
			if issuedCID == "" {
				if isDynamic {
					errParam = "ChatGPT did not return an issued client_id"
					m.pushLog(fmt.Sprintf("[ERROR] [ChatGPT SIWC] Missing client_id in dynamic callback (elapsed=%dms).", elapsedMs))
				} else {
					issuedCID = clientID
				}
			} else if !isValidIssuedClientID(issuedCID) {
				errParam = fmt.Sprintf("unexpected client_id format (len=%d)", len(issuedCID))
				m.pushLog(fmt.Sprintf("[ERROR] [ChatGPT SIWC] Unexpected client_id format in callback (has_oaiapp=%v, len=%d, elapsed=%dms).", strings.HasPrefix(issuedCID, "oaiapp_"), len(issuedCID), elapsedMs))
			} else if !isDynamic && issuedCID != clientID {
				errParam = "ChatGPT returned a different registration than expected"
				m.pushLog("[ERROR] [ChatGPT SIWC] Callback client_id mismatch against retained/saved registration.")
			}
			if errParam != "" {
				m.mu.Lock()
				m.oauthProvider = ProviderChatGPT
				m.oauthStatus = "OAuth error: " + errParam
				m.mu.Unlock()
			} else if exErr := m.exchangeChatGPTCode(attemptID, reauthAcctID, expectedSubject, issuedCID, gotScope, redirectURI, code, verifier, nonce, elapsedMs, isDynamic, retryingIssued); exErr != nil {
				errParam = exErr.Error()
			}
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		heading := "Connected!"
		msg := "Sign in with ChatGPT complete. You can close this tab and return to OpenWebUi."
		color := "#6ab972"
		if errParam != "" {
			heading = "Authorization Failed"
			msg = html.EscapeString(errParam)
			color = "#e06056"
		}
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>OpenWebUi — ChatGPT</title></head>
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
			m.pushLog("[WARN] [ChatGPT SIWC] Sign-in timed out.")
		}
	}()

	return nil
}

func (m *Manager) exchangeChatGPTCode(attemptID uint64, reauthAcctID, expectedSubject, issuedClientID, callbackScope, redirectURI, code, verifier, nonce string, elapsedMs int64, isDynamic, retryingIssued bool) error {
	form := buildChatGPTTokenForm(issuedClientID, redirectURI, code, verifier)

	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodPost, chatgptTokenURL, strings.NewReader(form.Encode()))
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
			m.oauthStatus = "OAuth error: Could not reach ChatGPT to complete sign-in."
		}
		m.mu.Unlock()
		m.pushLog("[ERROR] [ChatGPT SIWC] Token exchange network error.")
		return fmt.Errorf("could not reach ChatGPT to complete sign-in")
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tok chatGPTTokenResp
	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(body, &tok)
		errCode := sanitizeOAuthErrorCode(tok.Error)
		reqID := resp.Header.Get("x-request-id")
		if reqID == "" {
			reqID = "none"
		}
		diag := fmt.Sprintf("HTTP %d, code=%s, req=%s, elapsed=%dms", resp.StatusCode, errCode, reqID, elapsedMs)
		uiMsg := fmt.Sprintf("ChatGPT token exchange failed (HTTP %d). Start sign-in again.", resp.StatusCode)
		if errCode == "invalid_grant" && isValidIssuedClientID(issuedClientID) && reauthAcctID == "" {
			m.mu.Lock()
			m.pendingChatGPTClientID = issuedClientID
			m.mu.Unlock()
			uiMsg = "invalid_grant — issued registration retained. Click Sign in with ChatGPT once more."
		} else if errCode == "invalid_grant" {
			uiMsg = "ChatGPT rejected the authorization code (invalid_grant). Start sign-in again."
		} else if errCode == "invalid_client" && retryingIssued {
			m.mu.Lock()
			m.pendingChatGPTClientID = ""
			m.mu.Unlock()
			uiMsg = "Saved registration was rejected (invalid_client). Click Sign in with ChatGPT to re-register."
		} else if errCode != "" {
			uiMsg = fmt.Sprintf("ChatGPT token exchange failed (%s, HTTP %d). Start sign-in again.", errCode, resp.StatusCode)
		}
		m.mu.Lock()
		if m.oauthAttemptID == attemptID {
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: " + uiMsg
		}
		m.mu.Unlock()
		m.pushLog(fmt.Sprintf("[ERROR] [ChatGPT SIWC] Token exchange failed (%s)", diag))
		return fmt.Errorf("%s", uiMsg)
	}

	if err := json.Unmarshal(body, &tok); err != nil ||
		strings.TrimSpace(tok.AccessToken) == "" ||
		strings.TrimSpace(tok.IDToken) == "" ||
		(tok.TokenType != "" && !strings.EqualFold(tok.TokenType, "bearer")) ||
		tok.ExpiresIn <= 0 || tok.ExpiresIn > chatgptMaxTokenTTLSec {
		m.mu.Lock()
		if m.oauthAttemptID == attemptID {
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: ChatGPT returned an invalid token response. Start sign-in again."
		}
		m.mu.Unlock()
		m.pushLog("[ERROR] [ChatGPT SIWC] Token exchange returned invalid token payload.")
		return fmt.Errorf("ChatGPT returned an invalid token response")
	}

	m.mu.Lock()
	if m.pendingChatGPTClientID == issuedClientID {
		m.pendingChatGPTClientID = ""
	}
	m.mu.Unlock()

	claims, verr := verifyOpenAIIDToken(client, tok.IDToken, issuedClientID, nonce)
	if verr != nil {
		m.mu.Lock()
		if m.oauthAttemptID == attemptID {
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: Identity verification failed. Start sign-in again."
		}
		m.mu.Unlock()
		m.pushLog("[ERROR] [ChatGPT SIWC] ID token check failed: " + verr.Error())
		return fmt.Errorf("ChatGPT identity verification failed")
	}
	email, name, sub := claims.Email, claims.Name, claims.Sub

	// Reject re-auth if the user signed into a different ChatGPT account than the registration.
	if expectedSubject != "" && sub != expectedSubject {
		errMsg := "Signed in with a different ChatGPT account than the existing connection."
		m.mu.Lock()
		if m.oauthAttemptID == attemptID {
			m.oauthProvider = ProviderChatGPT
			m.oauthStatus = "OAuth error: " + errMsg
		}
		m.mu.Unlock()
		m.pushLog("[ERROR] [ChatGPT SIWC] Account mismatch during re-auth.")
		return fmt.Errorf("%s", errMsg)
	}

	if email == "" || name == "" {
		ue, un := fetchOAuthUserInfo(client, chatgptUserInfoURL, tok.AccessToken)
		if email == "" {
			email = ue
		}
		if name == "" {
			name = un
		}
	}

	// Per SIWC spec, use the token response's granted scope when deciding plan usage eligibility.
	grantedScopes := strings.TrimSpace(tok.Scope)
	if grantedScopes == "" {
		grantedScopes = callbackScope
	}
	label := name
	if label == "" {
		label = email
	}
	if label == "" {
		label = fmt.Sprintf("ChatGPT %d", time.Now().Unix()%1000)
	}
	expiresAtMs := time.Now().UnixMilli() + tok.ExpiresIn*1000
	earliestMs := parseEarliestRefreshMs(tok.EarliestRefreshAt)

	m.mu.Lock()
	updated := false
	for i := range m.store.cfg.Accounts {
		a := &m.store.cfg.Accounts[i]
		match := (reauthAcctID != "" && a.ID == reauthAcctID) ||
			(reauthAcctID == "" && a.Provider == ProviderChatGPT && a.EffectiveAuthType() == AuthChatGPTSIWC && a.ClientID == issuedClientID && (sub == "" || a.Subject == sub))
		if match {
			a.Label = label
			a.Email = email
			a.ClientID = issuedClientID
			a.Scopes = grantedScopes
			a.Subject = sub
			a.AccessToken = tok.AccessToken
			if tok.RefreshToken != "" {
				a.RefreshToken = tok.RefreshToken
			}
			a.IDToken = tok.IDToken
			a.ExpiresAtMs = expiresAtMs
			a.EarliestRefreshAtMs = earliestMs
			a.Enabled = true
			a.CooldownUntilMs = 0
			a.ConsecutiveFails = 0
			a.LastError = ""
			updated = true
			break
		}
	}
	if !updated {
		m.store.cfg.Accounts = append(m.store.cfg.Accounts, Account{
			ID:                  fmt.Sprintf("chatgpt-siwc-%d", time.Now().UnixNano()),
			Provider:            ProviderChatGPT,
			AuthType:            AuthChatGPTSIWC,
			Label:               label,
			Email:               email,
			ClientID:            issuedClientID,
			Scopes:              grantedScopes,
			Subject:             sub,
			AccessToken:         tok.AccessToken,
			RefreshToken:        tok.RefreshToken,
			IDToken:             tok.IDToken,
			ExpiresAtMs:         expiresAtMs,
			EarliestRefreshAtMs: earliestMs,
			Enabled:             true,
		})
	}
	cfg := m.store.cfg
	planOK := hasScope(grantedScopes, chatgptPlanScope)
	if m.oauthAttemptID == attemptID {
		m.oauthProvider = ProviderChatGPT
		if planOK {
			m.oauthStatus = "Connected " + label + "!"
			m.statusMsg = fmt.Sprintf("Connected ChatGPT account '%s'.", label)
		} else {
			m.oauthStatus = "Connected (plan usage not enabled — click Re-auth or use API Key)"
			m.statusMsg = fmt.Sprintf("ChatGPT '%s' connected without plan usage scope.", label)
		}
	}
	m.mu.Unlock()
	cfg.save()

	if planOK {
		m.pushLog(fmt.Sprintf("[OK] [ChatGPT SIWC] Connected '%s' (%s) with plan usage.", label, email))
		m.ProbeAll(ProviderChatGPT)
	} else {
		m.pushLog(fmt.Sprintf("[WARN] [ChatGPT SIWC] Connected '%s' (%s), but '%s' was not granted. Click Re-auth to enable plan usage, or add an API Key.", label, email, chatgptPlanScope))
	}
	return nil
}

func (m *Manager) refreshChatGPTSIWCToken(acct Account) (string, error) {
	// Serialize refreshes per account so concurrent requests never race a rotating refresh token.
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
	// Another goroutine may have already refreshed while we waited for the lock.
	if cur.AccessToken != "" && (cur.ExpiresAtMs == 0 || nowMs < cur.ExpiresAtMs-60_000) {
		return cur.AccessToken, nil
	}
	// Match OmniRoute & official SIWC SDK: never refresh before earliest_refresh_at.
	if cur.EarliestRefreshAtMs > nowMs {
		if cur.AccessToken != "" && cur.ExpiresAtMs > nowMs {
			return cur.AccessToken, nil
		}
		return "", fmt.Errorf("ChatGPT token refresh not ready yet — retry shortly")
	}
	if cur.RefreshToken == "" || !isValidIssuedClientID(cur.ClientID) {
		return "", fmt.Errorf("ChatGPT session expired — click Re-auth to sign in again")
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", cur.ClientID)
	form.Set("refresh_token", cur.RefreshToken)
	form.Set("resource", chatgptResource)

	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodPost, chatgptTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("ChatGPT token refresh temporarily unavailable")
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tok chatGPTTokenResp
	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(body, &tok)
		errCode := sanitizeOAuthErrorCode(tok.Error)
		if chatgptUnrecoverableRefreshCodes[errCode] {
			// Clear unusable tokens while retaining client_id/subject/email for seamless Re-auth.
			m.mu.Lock()
			for i := range m.store.cfg.Accounts {
				if m.store.cfg.Accounts[i].ID == cur.ID {
					m.store.cfg.Accounts[i].AccessToken = ""
					m.store.cfg.Accounts[i].RefreshToken = ""
					m.store.cfg.Accounts[i].ExpiresAtMs = 0
					m.store.cfg.Accounts[i].EarliestRefreshAtMs = 0
					break
				}
			}
			cfg := m.store.cfg
			m.mu.Unlock()
			cfg.save()
			return "", fmt.Errorf("ChatGPT session rejected (%s) — click Re-auth to sign in again", errCode)
		}
		return "", fmt.Errorf("ChatGPT token refresh temporarily unavailable (HTTP %d)", resp.StatusCode)
	}

	if err := json.Unmarshal(body, &tok); err != nil ||
		strings.TrimSpace(tok.AccessToken) == "" ||
		tok.ExpiresIn <= 0 || tok.ExpiresIn > chatgptMaxTokenTTLSec {
		return "", fmt.Errorf("ChatGPT token refresh returned an invalid response")
	}

	m.mu.Lock()
	for i := range m.store.cfg.Accounts {
		if m.store.cfg.Accounts[i].ID == cur.ID {
			m.store.cfg.Accounts[i].AccessToken = tok.AccessToken
			m.store.cfg.Accounts[i].ExpiresAtMs = time.Now().UnixMilli() + tok.ExpiresIn*1000
			m.store.cfg.Accounts[i].EarliestRefreshAtMs = parseEarliestRefreshMs(tok.EarliestRefreshAt)
			if tok.RefreshToken != "" {
				m.store.cfg.Accounts[i].RefreshToken = tok.RefreshToken
			}
			if tok.IDToken != "" {
				m.store.cfg.Accounts[i].IDToken = tok.IDToken
			}
			if strings.TrimSpace(tok.Scope) != "" {
				m.store.cfg.Accounts[i].Scopes = strings.TrimSpace(tok.Scope)
			}
			break
		}
	}
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	return tok.AccessToken, nil
}

func fetchChatGPTModelIDs(client *http.Client, bearerToken string) ([]string, error) {
	req, err := http.NewRequest(http.MethodGet, chatgptModelsURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", chatgptAgentNameHint)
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
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var ids []string
	// Per SIWC spec and OmniRoute: only expose entries marked visibility == "list", preserving order.
	for _, m := range parsed.Models {
		if m.Visibility != "list" {
			continue
		}
		if m.Slug == "" || seen[m.Slug] {
			continue
		}
		seen[m.Slug] = true
		ids = append(ids, m.Slug)
	}
	if len(ids) == 0 && len(parsed.Models) == 0 {
		for _, m := range parsed.Data {
			if m.ID == "" || !isChatCandidate(m.ID) || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

func convertOpenAIToResponsesReq(modelID string, payload map[string]any) ([]byte, error) {
	rawMsgs, _ := payload["messages"].([]any)
	var input []map[string]any

	for _, rm := range rawMsgs {
		msg, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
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
	}
	if len(input) == 0 {
		return nil, fmt.Errorf("no messages provided")
	}

	// OpenAI SIWC /v1/responses requires store: false and stream: true.
	// Sampling/limit fields like temperature/top_p/max_tokens are omitted per SIWC spec.
	reqBody := map[string]any{
		"model":  modelID,
		"input":  input,
		"store":  false,
		"stream": true,
	}
	return json.Marshal(reqBody)
}

func probeChatGPTModel(client *http.Client, bearerToken, modelID string) (bool, int64, string) {
	body, _ := json.Marshal(map[string]any{
		"model":  modelID,
		"input":  []map[string]any{{"role": "user", "content": "Reply with OK."}},
		"store":  false,
		"stream": true,
	})
	req, err := http.NewRequest(http.MethodPost, chatgptResponsesURL, bytes.NewReader(body))
	if err != nil {
		return false, 0, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", chatgptAgentNameHint)

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return false, latency, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		code := extractAPIErrorCode(errBytes)
		msg := formatChatGPTErrorMessage(code, extractAPIErrorMessage(errBytes))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		} else {
			msg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, msg)
		}
		return false, latency, msg
	}

	// Per SIWC spec, wait for the terminal response.completed event (errors like
	// subscription_sharing_usage_limit_exceeded can arrive as response.failed after response.created).
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 32*1024), 512*1024)
	sawOutput := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var evt responsesEvent
		if json.Unmarshal([]byte(data), &evt) != nil {
			continue
		}
		switch evt.Type {
		case "error", "response.failed":
			code := strings.ToLower(strings.TrimSpace(evt.Code))
			if code == "" {
				code = strings.ToLower(strings.TrimSpace(evt.Response.Error.Code))
			}
			msg := evt.Message
			if msg == "" {
				msg = evt.Response.Error.Message
			}
			if msg == "" {
				msg = evt.Error.Message
			}
			if code == "" {
				code = strings.ToLower(strings.TrimSpace(evt.Error.Code))
			}
			msg = formatChatGPTErrorMessage(code, msg)
			if msg == "" {
				msg = "response failed"
			}
			return false, time.Since(start).Milliseconds(), msg
		case "response.output_text.delta":
			if evt.Delta != "" {
				sawOutput = true
			}
		case "response.completed":
			return true, time.Since(start).Milliseconds(), ""
		case "response.incomplete":
			if sawOutput {
				return true, time.Since(start).Milliseconds(), ""
			}
			return false, time.Since(start).Milliseconds(), "response incomplete"
		}
	}
	return false, time.Since(start).Milliseconds(), "stream ended before response.completed"
}

func doChatGPTResponsesChat(ctx context.Context, client *http.Client, bearerToken, modelID string, payload map[string]any) (*http.Response, error) {
	body, err := convertOpenAIToResponsesReq(modelID, payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatgptResponsesURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", chatgptAgentNameHint)
	return client.Do(req)
}

type responsesEvent struct {
	Type        string `json:"type"`
	Code        string `json:"code"`
	Delta       string `json:"delta"`
	Message     string `json:"message"`
	OutputIndex int    `json:"output_index"`
	ItemID      string `json:"item_id"`
	Item        *struct {
		ID        string `json:"id"`
		Type      string `json:"type"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"item"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Response struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	} `json:"response"`
}

func responsesEventFailure(evt responsesEvent) (string, string) {
	code := strings.ToLower(strings.TrimSpace(evt.Code))
	if code == "" {
		code = strings.ToLower(strings.TrimSpace(evt.Response.Error.Code))
	}
	if code == "" {
		code = strings.ToLower(strings.TrimSpace(evt.Error.Code))
	}
	msg := evt.Message
	if msg == "" {
		msg = evt.Response.Error.Message
	}
	if msg == "" {
		msg = evt.Error.Message
	}
	msg = formatChatGPTErrorMessage(code, msg)
	if msg == "" {
		msg = "ChatGPT response failed"
	}
	return code, msg
}

func writeResponsesAsOpenAISSE(w http.ResponseWriter, body io.Reader, modelID string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	id := fmt.Sprintf("chatcmpl-chatgpt-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	sentRole := false
	finishReason := "stop"
	completed := false
	var streamErr string
	toolIdxByItem := make(map[string]int)
	toolCount := 0

	emitChunk := func(delta map[string]any, finish any) {
		chunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   modelID,
			"choices": []map[string]any{
				{"index": 0, "delta": delta, "finish_reason": finish},
			},
		}
		b, err := json.Marshal(chunk)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var evt responsesEvent
		if json.Unmarshal([]byte(data), &evt) != nil {
			continue
		}
		switch evt.Type {
		case "response.output_text.delta":
			if evt.Delta == "" {
				continue
			}
			delta := map[string]any{"content": evt.Delta}
			if !sentRole {
				delta["role"] = "assistant"
				sentRole = true
			}
			emitChunk(delta, nil)
		case "response.reasoning_summary_text.delta":
			if evt.Delta == "" {
				continue
			}
			delta := map[string]any{"reasoning_content": evt.Delta}
			if !sentRole {
				delta["role"] = "assistant"
				sentRole = true
			}
			emitChunk(delta, nil)
		case "response.output_item.added":
			if evt.Item != nil && evt.Item.Type == "function_call" {
				idx := toolCount
				toolCount++
				if evt.Item.ID != "" {
					toolIdxByItem[evt.Item.ID] = idx
				}
				callID := evt.Item.CallID
				if callID == "" {
					callID = evt.Item.ID
				}
				delta := map[string]any{
					"tool_calls": []map[string]any{{
						"index": idx,
						"id":    callID,
						"type":  "function",
						"function": map[string]any{
							"name":      evt.Item.Name,
							"arguments": evt.Item.Arguments,
						},
					}},
				}
				if !sentRole {
					delta["role"] = "assistant"
					sentRole = true
				}
				finishReason = "tool_calls"
				emitChunk(delta, nil)
			}
		case "response.function_call_arguments.delta":
			if evt.Delta == "" {
				continue
			}
			idx, ok := toolIdxByItem[evt.ItemID]
			if !ok {
				idx = 0
			}
			emitChunk(map[string]any{
				"tool_calls": []map[string]any{{
					"index": idx,
					"function": map[string]any{
						"arguments": evt.Delta,
					},
				}},
			}, nil)
		case "response.output_item.done":
			if evt.Item != nil && evt.Item.Type == "function_call" {
				if _, seen := toolIdxByItem[evt.Item.ID]; !seen {
					idx := toolCount
					toolCount++
					if evt.Item.ID != "" {
						toolIdxByItem[evt.Item.ID] = idx
					}
					callID := evt.Item.CallID
					if callID == "" {
						callID = evt.Item.ID
					}
					delta := map[string]any{
						"tool_calls": []map[string]any{{
							"index": idx,
							"id":    callID,
							"type":  "function",
							"function": map[string]any{
								"name":      evt.Item.Name,
								"arguments": evt.Item.Arguments,
							},
						}},
					}
					if !sentRole {
						delta["role"] = "assistant"
						sentRole = true
					}
					finishReason = "tool_calls"
					emitChunk(delta, nil)
				}
			}
		case "response.completed":
			completed = true
		case "response.incomplete":
			completed = true
			if finishReason != "tool_calls" {
				finishReason = "length"
			}
		case "response.failed", "error":
			_, streamErr = responsesEventFailure(evt)
		}
	}

	if streamErr != "" {
		errPayload, _ := json.Marshal(map[string]any{
			"error": map[string]any{"message": streamErr, "type": "upstream_error"},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", errPayload)
	} else if !completed && !sentRole {
		errPayload, _ := json.Marshal(map[string]any{
			"error": map[string]any{"message": "ChatGPT stream ended before response.completed", "type": "upstream_error"},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", errPayload)
	}

	emitChunk(map[string]any{}, finishReason)
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
}

func writeResponsesAsOpenAIJSON(w http.ResponseWriter, body io.Reader, modelID string) error {
	var textBuf, reasonBuf strings.Builder
	var toolCalls []map[string]any
	var usage map[string]any
	var streamErr string
	completed := false
	finishReason := "stop"

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var evt responsesEvent
		if json.Unmarshal([]byte(data), &evt) != nil {
			continue
		}
		switch evt.Type {
		case "response.output_text.delta":
			textBuf.WriteString(evt.Delta)
		case "response.reasoning_summary_text.delta":
			reasonBuf.WriteString(evt.Delta)
		case "response.output_item.done":
			if evt.Item != nil && evt.Item.Type == "function_call" {
				callID := evt.Item.CallID
				if callID == "" {
					callID = evt.Item.ID
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   callID,
					"type": "function",
					"function": map[string]any{
						"name":      evt.Item.Name,
						"arguments": evt.Item.Arguments,
					},
				})
				finishReason = "tool_calls"
			}
		case "response.completed":
			completed = true
			if evt.Response.Usage != nil {
				usage = map[string]any{
					"prompt_tokens":     evt.Response.Usage.InputTokens,
					"completion_tokens": evt.Response.Usage.OutputTokens,
					"total_tokens":      evt.Response.Usage.TotalTokens,
				}
			}
		case "response.incomplete":
			completed = true
			if finishReason != "tool_calls" {
				finishReason = "length"
			}
		case "response.failed", "error":
			_, streamErr = responsesEventFailure(evt)
		}
	}
	if streamErr != "" && textBuf.Len() == 0 && len(toolCalls) == 0 {
		return fmt.Errorf("%s", streamErr)
	}
	if !completed && textBuf.Len() == 0 && len(toolCalls) == 0 {
		return fmt.Errorf("ChatGPT stream ended before response.completed")
	}

	msg := map[string]any{"role": "assistant", "content": textBuf.String()}
	if reasonBuf.Len() > 0 {
		msg["reasoning_content"] = reasonBuf.String()
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	out := map[string]any{
		"id":      fmt.Sprintf("chatcmpl-chatgpt-%d", time.Now().UnixNano()),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   modelID,
		"choices": []map[string]any{
			{"index": 0, "message": msg, "finish_reason": finishReason},
		},
	}
	if usage != nil {
		out["usage"] = usage
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(out)
}

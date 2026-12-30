package router

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type oauthTokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

type oauthUserInfoResp struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

func randomBase64URL(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (m *Manager) GetOAuthAppConfig(pid ProviderID) OAuthAppConfig {
	m.mu.Lock()
	var app OAuthAppConfig
	if m.store.cfg.OAuthApps != nil {
		app = m.store.cfg.OAuthApps[pid]
	}
	m.mu.Unlock()

	// Fallback to developer-provided environment variables so end users can sign in with one click.
	if app.ClientID == "" {
		switch pid {
		case ProviderGoogle:
			app.ClientID = strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
			if app.ClientSecret == "" {
				app.ClientSecret = strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_SECRET"))
			}
		case ProviderChatGPT:
			app.ClientID = strings.TrimSpace(os.Getenv("OPENAI_OAUTH_CLIENT_ID"))
			if app.ClientSecret == "" {
				app.ClientSecret = strings.TrimSpace(os.Getenv("OPENAI_OAUTH_CLIENT_SECRET"))
			}
		}
	}
	return app
}

func (m *Manager) SetOAuthAppConfig(pid ProviderID, app OAuthAppConfig) {
	app.ClientID = strings.TrimSpace(app.ClientID)
	app.ClientSecret = strings.TrimSpace(app.ClientSecret)
	app.AuthURL = strings.TrimSpace(app.AuthURL)
	app.TokenURL = strings.TrimSpace(app.TokenURL)
	app.Scopes = strings.TrimSpace(app.Scopes)

	m.mu.Lock()
	if m.store.cfg.OAuthApps == nil {
		m.store.cfg.OAuthApps = map[ProviderID]OAuthAppConfig{}
	}
	m.store.cfg.OAuthApps[pid] = app
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	m.notify()
}

func (m *Manager) resolvedOAuthEndpoints(pid ProviderID) (OAuthAppConfig, string, string, string, error) {
	meta, ok := MetaFor(pid)
	if !ok {
		return OAuthAppConfig{}, "", "", "", fmt.Errorf("unknown provider: %s", pid)
	}
	app := m.GetOAuthAppConfig(pid)
	if app.ClientID == "" {
		return app, "", "", "", fmt.Errorf("enter your OAuth Client ID first")
	}
	authURL := app.AuthURL
	if authURL == "" {
		authURL = meta.AuthURL
	}
	tokenURL := app.TokenURL
	if tokenURL == "" {
		tokenURL = meta.TokenURL
	}
	scopes := app.Scopes
	if scopes == "" {
		scopes = meta.DefaultScopes
	}
	if authURL == "" || tokenURL == "" {
		return app, "", "", "", fmt.Errorf("OAuth endpoints are not configured for %s", meta.Name)
	}
	return app, authURL, tokenURL, scopes, nil
}

const OAuthCallbackURL = "http://127.0.0.1:20129/callback"

// CancelOAuth stops any active browser sign-in callback listener and resets pending state.
func (m *Manager) CancelOAuth() {
	m.mu.Lock()
	cancel := m.oauthCancel
	m.oauthAttemptID++
	m.oauthCancel = nil
	wasPending := m.oauthPending
	m.oauthPending = false
	if wasPending {
		m.oauthStatus = "Sign-in cancelled."
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if wasPending {
		m.pushLog("[INFO] OAuth sign-in cancelled.")
	} else {
		m.notify()
	}
}

// StartOAuthFlow runs a standard OAuth 2.0 Authorization Code + PKCE (S256) flow via a local loopback callback.
func (m *Manager) StartOAuthFlow(pid ProviderID, openBrowser func(string)) error {
	if pid == ProviderChatGPT {
		return m.StartCodexOAuth("", openBrowser)
	}
	meta, _ := MetaFor(pid)
	app, authURL, tokenURL, scopes, err := m.resolvedOAuthEndpoints(pid)
	if err != nil {
		m.mu.Lock()
		m.oauthProvider = pid
		m.oauthStatus = "OAuth error: " + err.Error()
		m.mu.Unlock()
		m.pushLog("[ERROR] " + err.Error())
		return err
	}

	verifier, err := randomBase64URL(32)
	if err != nil {
		return err
	}
	state, err := randomBase64URL(16)
	if err != nil {
		return err
	}

	// Prefer the fixed port 20129 so Web application OAuth clients can whitelist one exact redirect URI;
	// fall back to an ephemeral port only if 20129 is already in use.
	ln, err := net.Listen("tcp", "127.0.0.1:20129")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	cancelCh := make(chan struct{})
	m.mu.Lock()
	if m.oauthCancel != nil {
		m.oauthCancel()
	}
	m.oauthAttemptID++
	attemptID := m.oauthAttemptID
	closed := false
	closeSrv := func() {
		if !closed {
			closed = true
			close(cancelCh)
			_ = ln.Close()
		}
	}
	m.oauthCancel = closeSrv
	m.oauthPending = true
	m.oauthProvider = pid
	m.oauthStatus = fmt.Sprintf("Waiting for browser sign-in (%s)...", meta.Name)
	m.mu.Unlock()
	m.pushLog(fmt.Sprintf("[INFO] [%s] Starting OAuth 2.0 + PKCE sign-in on %s", meta.Name, redirectURI))

	q := url.Values{}
	q.Set("client_id", app.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", scopes)
	q.Set("state", state)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	fullAuthURL := authURL + "?" + q.Encode()

	codeCh := make(chan struct {
		code string
		err  string
	}, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		qParams := r.URL.Query()
		gotState := qParams.Get("state")
		code := strings.TrimSpace(qParams.Get("code"))
		errParam := ""

		// Always validate state and duplicate parameters before trusting any error or code.
		if len(qParams["state"]) != 1 || gotState != state {
			errParam = "invalid OAuth state parameter"
		} else if len(qParams["code"]) > 1 || len(qParams["error"]) > 1 {
			errParam = "duplicate callback parameters received"
		} else if qParams.Has("error") {
			errParam = qParams.Get("error")
			if errParam == "" {
				errParam = "authorization denied"
			}
		}

		// Exchange token before rendering the browser result so Connected! only appears on real success.
		if errParam == "" && code != "" {
			if exErr := m.exchangeOAuthCode(pid, meta, app, tokenURL, redirectURI, code, verifier); exErr != nil {
				errParam = exErr.Error()
			}
		} else if errParam == "" {
			errParam = "authorization cancelled"
		} else {
			m.mu.Lock()
			if m.oauthAttemptID == attemptID {
				m.oauthProvider = pid
				m.oauthStatus = "OAuth error: " + errParam
			}
			m.mu.Unlock()
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		heading := "Connected!"
		msg := "Authorization complete. You can close this tab and return to OpenWebUi."
		color := "#6ab972"
		if errParam != "" {
			heading = "Authorization Failed"
			msg = html.EscapeString(errParam)
			color = "#e06056"
		}
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>OpenWebUi OAuth</title></head>
<body style="background:#1e1e1a;color:#ecece6;font-family:'Segoe UI',system-ui,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0">
<div style="background:#24241f;border:1px solid #42423a;border-radius:12px;padding:32px 36px;text-align:center;max-width:420px">
<h2 style="color:%s;margin:0 0 10px">%s</h2><p style="color:#d4d4ce;margin:0;font-size:14px">%s</p></div></body></html>`, color, heading, msg)

		select {
		case codeCh <- struct {
			code string
			err  string
		}{code: code, err: errParam}:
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
		case <-codeCh:
		case <-cancelCh:
		case <-time.After(3 * time.Minute):
			m.mu.Lock()
			if m.oauthAttemptID == attemptID {
				m.oauthProvider = pid
				m.oauthStatus = "OAuth sign-in timed out."
			}
			m.mu.Unlock()
			m.pushLog(fmt.Sprintf("[WARN] [%s] OAuth sign-in timed out.", meta.Name))
		}
	}()

	return nil
}

func (m *Manager) exchangeOAuthCode(pid ProviderID, meta ProviderMeta, app OAuthAppConfig, tokenURL, redirectURI, code, verifier string) error {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", app.ClientID)
	if app.ClientSecret != "" {
		form.Set("client_secret", app.ClientSecret)
	}
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.PostForm(tokenURL, form)
	if err != nil {
		m.mu.Lock()
		m.oauthProvider = pid
		m.oauthStatus = "OAuth error: Token exchange error: " + err.Error()
		m.mu.Unlock()
		m.pushLog("[ERROR] Token exchange failed: " + err.Error())
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var tok oauthTokenResp
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &tok) != nil || tok.AccessToken == "" {
		_ = json.Unmarshal(body, &tok)
		msg := tok.ErrorDesc
		if msg == "" {
			msg = tok.Error
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		if strings.Contains(strings.ToLower(msg), "client_secret is missing") {
			msg = "client_secret is missing — open 'OAuth App...' and paste your Google Client Secret"
		}
		m.mu.Lock()
		m.oauthProvider = pid
		m.oauthStatus = "OAuth error: " + msg
		m.mu.Unlock()
		m.pushLog("[ERROR] Token exchange failed: " + msg)
		return fmt.Errorf("%s", msg)
	}

	email, name := fetchOAuthUserInfo(client, meta.UserInfoURL, tok.AccessToken)
	label := name
	if label == "" {
		label = email
	}
	if label == "" {
		label = fmt.Sprintf("OAuth Account %d", time.Now().Unix()%1000)
	}

	expiresIn := tok.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	acct := Account{
		ID:           fmt.Sprintf("%s-oauth-%d", pid, time.Now().UnixNano()),
		Provider:     pid,
		AuthType:     AuthOAuth,
		Label:        label,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAtMs:  time.Now().UnixMilli() + expiresIn*1000,
		Email:        email,
		Enabled:      true,
	}

	m.mu.Lock()
	m.store.cfg.Accounts = append(m.store.cfg.Accounts, acct)
	cfg := m.store.cfg
	m.oauthProvider = pid
	m.oauthStatus = "Connected " + label + "!"
	m.statusMsg = fmt.Sprintf("Connected OAuth account '%s' (%s).", label, meta.Prefix)
	m.mu.Unlock()
	cfg.save()
	m.pushLog(fmt.Sprintf("[OK] [%s] Connected OAuth account '%s' (%s).", meta.Name, label, email))
	m.ProbeAll(pid)
	return nil
}

func fetchOAuthUserInfo(client *http.Client, userInfoURL, accessToken string) (string, string) {
	if userInfoURL == "" {
		return "", ""
	}
	req, err := http.NewRequest(http.MethodGet, userInfoURL, nil)
	if err != nil {
		return "", ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
	if err != nil {
		return "", ""
	}
	defer func() { _ = resp.Body.Close() }()
	var info oauthUserInfoResp
	if json.NewDecoder(resp.Body).Decode(&info) != nil {
		return "", ""
	}
	return info.Email, info.Name
}

// resolveBearerToken returns a valid API key or refreshed OAuth access token for acctID.
func (m *Manager) resolveBearerToken(acctID string) (string, error) {
	m.mu.Lock()
	var acct *Account
	for i := range m.store.cfg.Accounts {
		if m.store.cfg.Accounts[i].ID == acctID {
			cp := m.store.cfg.Accounts[i]
			acct = &cp
			break
		}
	}
	if acct == nil {
		m.mu.Unlock()
		return "", fmt.Errorf("account not found")
	}
	if acct.EffectiveAuthType() == AuthAPIKey {
		m.mu.Unlock()
		return acct.APIKey, nil
	}
	nowMs := time.Now().UnixMilli()
	if acct.AccessToken != "" && (acct.ExpiresAtMs == 0 || nowMs < acct.ExpiresAtMs-60_000) {
		tok := acct.AccessToken
		m.mu.Unlock()
		return tok, nil
	}
	if acct.EffectiveAuthType() == AuthCodexOAuth {
		cp := *acct
		m.mu.Unlock()
		return m.refreshCodexOAuthToken(cp)
	}
	if acct.EffectiveAuthType() == AuthChatGPTSIWC {
		cp := *acct
		m.mu.Unlock()
		return m.refreshChatGPTSIWCToken(cp)
	}
	refreshToken := acct.RefreshToken
	pid := acct.Provider
	app := m.store.cfg.OAuthApps[pid]
	m.mu.Unlock()

	if refreshToken == "" {
		return "", fmt.Errorf("OAuth token expired and no refresh token available")
	}
	meta, _ := MetaFor(pid)
	tokenURL := app.TokenURL
	if tokenURL == "" {
		tokenURL = meta.TokenURL
	}
	if tokenURL == "" || app.ClientID == "" {
		return "", fmt.Errorf("missing OAuth Client ID / token URL for token refresh")
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", app.ClientID)
	if app.ClientSecret != "" {
		form.Set("client_secret", app.ClientSecret)
	}
	form.Set("refresh_token", refreshToken)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.PostForm(tokenURL, form)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var tok oauthTokenResp
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil || tok.AccessToken == "" {
		return "", fmt.Errorf("refresh failed: %s %s", tok.Error, tok.ErrorDesc)
	}
	expiresIn := tok.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}

	m.mu.Lock()
	for i := range m.store.cfg.Accounts {
		if m.store.cfg.Accounts[i].ID == acctID {
			m.store.cfg.Accounts[i].AccessToken = tok.AccessToken
			m.store.cfg.Accounts[i].ExpiresAtMs = time.Now().UnixMilli() + expiresIn*1000
			if tok.RefreshToken != "" {
				m.store.cfg.Accounts[i].RefreshToken = tok.RefreshToken
			}
			break
		}
	}
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	return tok.AccessToken, nil
}

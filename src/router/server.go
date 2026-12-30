package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

type Status int

const (
	StatusStopped Status = iota
	StatusRunning
)

func (s Status) Label() string {
	if s == StatusRunning {
		return "Running"
	}
	return "Stopped"
}

type Snapshot struct {
	Port          int
	StickyMode    bool
	Status        Status
	Probing       bool
	OAuthPending  bool
	OAuthProvider ProviderID
	OAuthStatus   string
	OAuthApps     map[ProviderID]OAuthAppConfig
	BaseURL       string
	Accounts      []Account
	Models        []ModelStatus
	HealthyCnt    int
	Logs          []string
	StatusMsg     string
}

type Manager struct {
	mu                     sync.Mutex
	store                  configStore
	rot                    *rotationState
	status                 Status
	probing                bool
	autoProbed             bool
	oauthPending           bool
	oauthProvider          ProviderID
	oauthStatus            string
	oauthCancel            func()
	oauthAttemptID         uint64
	pendingChatGPTClientID string
	refreshMu              map[string]*sync.Mutex
	models                 []ModelStatus
	logs                   []string
	statusMsg              string
	httpSrv                *http.Server
	client                 *http.Client
	onChange               func()
}

func NewManager(onChange func()) *Manager {
	return &Manager{
		store:     configStore{cfg: loadConfig()},
		rot:       newRotationState(),
		refreshMu: make(map[string]*sync.Mutex),
		client:    &http.Client{Timeout: 120 * time.Second},
		onChange:  onChange,
	}
}

func (m *Manager) refreshLockFor(acctID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refreshMu == nil {
		m.refreshMu = make(map[string]*sync.Mutex)
	}
	mu, ok := m.refreshMu[acctID]
	if !ok {
		mu = &sync.Mutex{}
		m.refreshMu[acctID] = mu
	}
	return mu
}

func (m *Manager) notify() {
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) pushLog(line string) {
	m.mu.Lock()
	if len(m.logs) >= 250 {
		m.logs = append([]string(nil), m.logs[50:]...)
	}
	m.logs = append(m.logs, line)
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) ClearLogs() {
	m.mu.Lock()
	m.logs = nil
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	accts := make([]Account, len(m.store.cfg.Accounts))
	copy(accts, m.store.cfg.Accounts)
	mods := make([]ModelStatus, len(m.models))
	copy(mods, m.models)
	healthy := 0
	for _, ms := range mods {
		if ms.Healthy {
			healthy++
		}
	}
	logs := make([]string, len(m.logs))
	copy(logs, m.logs)
	oauthApps := make(map[ProviderID]OAuthAppConfig, len(m.store.cfg.OAuthApps))
	for k, v := range m.store.cfg.OAuthApps {
		oauthApps[k] = v
	}
	return Snapshot{
		Port:          m.store.cfg.Port,
		StickyMode:    m.store.cfg.StickyMode,
		Status:        m.status,
		Probing:       m.probing,
		OAuthPending:  m.oauthPending,
		OAuthProvider: m.oauthProvider,
		OAuthStatus:   m.oauthStatus,
		OAuthApps:     oauthApps,
		BaseURL:       fmt.Sprintf("http://127.0.0.1:%d/v1", m.store.cfg.Port),
		Accounts:      accts,
		Models:        mods,
		HealthyCnt:    healthy,
		Logs:          logs,
		StatusMsg:     m.statusMsg,
	}
}

func (m *Manager) SetPort(port int) {
	if port <= 1024 || port > 65535 {
		return
	}
	m.mu.Lock()
	m.store.cfg.Port = port
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	m.notify()
}

func (m *Manager) ToggleSticky() {
	m.mu.Lock()
	m.store.cfg.StickyMode = !m.store.cfg.StickyMode
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	m.notify()
}

func (m *Manager) AddAccount(provider ProviderID, label, apiKey string) error {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return fmt.Errorf("API key is empty")
	}
	label = strings.TrimSpace(label)
	m.mu.Lock()
	if label == "" {
		count := 0
		for _, a := range m.store.cfg.Accounts {
			if a.Provider == provider {
				count++
			}
		}
		label = fmt.Sprintf("Account %d", count+1)
	}
	acct := Account{
		ID:       fmt.Sprintf("%s-%d", provider, time.Now().UnixNano()),
		Provider: provider,
		AuthType: AuthAPIKey,
		Label:    label,
		APIKey:   apiKey,
		Enabled:  true,
	}
	m.store.cfg.Accounts = append(m.store.cfg.Accounts, acct)
	cfg := m.store.cfg
	m.statusMsg = fmt.Sprintf("Added %s (%s).", label, provider)
	m.mu.Unlock()
	cfg.save()
	m.pushLog(fmt.Sprintf("[OK] Added %s account '%s' (%s).", provider, label, acct.MaskedKey()))
	return nil
}

func (m *Manager) ToggleAccount(acctID string) {
	m.mu.Lock()
	for i := range m.store.cfg.Accounts {
		if m.store.cfg.Accounts[i].ID == acctID {
			m.store.cfg.Accounts[i].Enabled = !m.store.cfg.Accounts[i].Enabled
			break
		}
	}
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	m.notify()
}

func (m *Manager) RemoveAccount(acctID string) {
	m.mu.Lock()
	kept := make([]Account, 0, len(m.store.cfg.Accounts))
	for _, a := range m.store.cfg.Accounts {
		if a.ID != acctID {
			kept = append(kept, a)
		}
	}
	m.store.cfg.Accounts = kept
	delete(m.refreshMu, acctID)
	cfg := m.store.cfg
	m.mu.Unlock()
	cfg.save()
	m.pushLog("[INFO] Removed account.")
}

func (m *Manager) SetStatusMsg(msg string) {
	m.mu.Lock()
	m.statusMsg = msg
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) replaceProviderModels(provider ProviderID, list []ModelStatus) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Healthy != list[j].Healthy {
			return list[i].Healthy
		}
		return list[i].LatencyMs < list[j].LatencyMs
	})
	m.mu.Lock()
	kept := make([]ModelStatus, 0, len(m.models)+len(list))
	for _, old := range m.models {
		if old.Provider != provider {
			kept = append(kept, old)
		}
	}
	kept = append(kept, list...)
	m.models = kept
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) upsertHealthyModel(ms ModelStatus) {
	if !ms.Healthy {
		return
	}
	m.mu.Lock()
	found := false
	for i := range m.models {
		if m.models[i].FullID == ms.FullID {
			m.models[i] = ms
			found = true
			break
		}
	}
	if !found {
		m.models = append(m.models, ms)
	}
	sort.Slice(m.models, func(i, j int) bool {
		if m.models[i].Healthy != m.models[j].Healthy {
			return m.models[i].Healthy
		}
		if m.models[i].LatencyMs != m.models[j].LatencyMs {
			return m.models[i].LatencyMs < m.models[j].LatencyMs
		}
		return m.models[i].FullID < m.models[j].FullID
	})
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) shouldAutoProbe() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.autoProbed || m.probing {
		return false
	}
	for _, a := range m.store.cfg.Accounts {
		if a.Enabled {
			m.autoProbed = true
			return true
		}
	}
	return false
}

func normalizeAPIPath(rawPath string) string {
	if rawPath == "" {
		return "/"
	}
	var b strings.Builder
	b.Grow(len(rawPath))
	prevSlash := false
	for i := 0; i < len(rawPath); i++ {
		c := rawPath[i]
		if c == '/' {
			if prevSlash {
				continue
			}
			prevSlash = true
		} else {
			prevSlash = false
		}
		b.WriteByte(c)
	}
	p := b.String()
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
		if p == "" {
			p = "/"
		}
	}
	return p
}

func isLoopbackOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func setCORSHeaders(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	if !isLoopbackOrigin(origin) {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	reqHdrs := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers"))
	if reqHdrs == "" {
		reqHdrs = "Content-Type, Authorization, HTTP-Referer, X-Title, OpenAI-Beta"
	}
	w.Header().Set("Access-Control-Allow-Headers", reqHdrs)
	return true
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	errType := "invalid_request_error"
	if status >= 500 {
		errType = "server_error"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    errType,
		},
	})
}

func (m *Manager) buildHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !setCORSHeaders(w, r) {
			writeJSONError(w, http.StatusForbidden, "cross-origin requests from non-loopback origins are blocked")
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Normalize repeated and trailing slashes so base URLs like .../v1/ never trigger 301 redirects on POST.
		p := normalizeAPIPath(r.URL.Path)
		switch {
		case p == "/" || p == "/v1":
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			m.handleInfo(w, r)
		case p == "/health" || p == "/v1/health":
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			m.handleHealth(w, r)
		case p == "/models" || p == "/v1/models":
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			m.handleModels(w, r)
		case strings.HasPrefix(p, "/v1/models/"):
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			m.handleModelByID(w, strings.TrimPrefix(p, "/v1/models/"))
		case strings.HasPrefix(p, "/models/"):
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			m.handleModelByID(w, strings.TrimPrefix(p, "/models/"))
		case p == "/chat/completions" || p == "/v1/chat/completions":
			m.handleChatCompletions(w, r)
		default:
			writeJSONError(w, http.StatusNotFound, "endpoint not found: "+p)
		}
	})
}

func (m *Manager) Start() {
	m.mu.Lock()
	if m.status == StatusRunning {
		m.mu.Unlock()
		return
	}
	port := m.store.cfg.Port
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	m.mu.Unlock()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		m.mu.Lock()
		m.status = StatusStopped
		m.statusMsg = "Server error: " + err.Error()
		m.mu.Unlock()
		m.pushLog("[ERROR] Router server failed to bind " + addr + ": " + err.Error())
		return
	}

	baseURL := fmt.Sprintf("http://%s/v1", addr)
	srv := &http.Server{
		Addr:              addr,
		Handler:           m.buildHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	m.mu.Lock()
	if m.status == StatusRunning {
		m.mu.Unlock()
		_ = ln.Close()
		return
	}
	m.httpSrv = srv
	m.status = StatusRunning
	m.statusMsg = fmt.Sprintf("Listening on %s (no API key required)", baseURL)
	m.mu.Unlock()
	m.pushLog(fmt.Sprintf("[OK] Built-in Router listening on %s (no API key required)", baseURL))

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			m.mu.Lock()
			if m.httpSrv == srv {
				m.httpSrv = nil
				m.status = StatusStopped
				m.statusMsg = "Server error: " + err.Error()
			}
			m.mu.Unlock()
			m.pushLog("[ERROR] Router server failed: " + err.Error())
		}
	}()

	if m.shouldAutoProbe() {
		m.ProbeAll("")
	} else {
		m.mu.Lock()
		cachedHealthy := 0
		for _, ms := range m.models {
			if ms.Healthy {
				cachedHealthy++
			}
		}
		m.mu.Unlock()
		if cachedHealthy > 0 {
			m.pushLog("[INFO] Using cached responding models from this session (click Probe Models to refresh).")
		}
	}
}

func (m *Manager) Stop() {
	m.mu.Lock()
	srv := m.httpSrv
	m.httpSrv = nil
	m.status = StatusStopped
	m.statusMsg = "Router stopped."
	m.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		m.pushLog("[INFO] Built-in Router stopped.")
	} else {
		m.notify()
	}
}

func (m *Manager) handleInfo(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	port := m.store.cfg.Port
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":           "ok",
		"auth":             "none",
		"api_key_required": false,
		"base_url":         fmt.Sprintf("http://127.0.0.1:%d/v1", port),
		"endpoints": map[string]string{
			"health":           "/health",
			"models":           "/v1/models",
			"chat_completions": "/v1/chat/completions",
		},
	})
}

func (m *Manager) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok","auth":"none","api_key_required":false}`))
}

func (m *Manager) handleModels(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	var data []map[string]any
	for _, ms := range m.models {
		if !ms.Healthy {
			continue
		}
		data = append(data, map[string]any{
			"id":       ms.FullID,
			"object":   "model",
			"owned_by": string(ms.Provider),
		})
	}
	m.mu.Unlock()
	if data == nil {
		data = []map[string]any{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   data,
	})
}

func (m *Manager) handleModelByID(w http.ResponseWriter, modelID string) {
	m.mu.Lock()
	var found *ModelStatus
	for i := range m.models {
		ms := &m.models[i]
		if ms.Healthy && (ms.FullID == modelID || ms.ID == modelID) {
			cp := *ms
			found = &cp
			break
		}
	}
	m.mu.Unlock()
	if found == nil {
		writeJSONError(w, http.StatusNotFound, "model not found: "+modelID)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":       found.FullID,
		"object":   "model",
		"owned_by": string(found.Provider),
	})
}

func (m *Manager) resolveTarget(reqModel string) (ProviderMeta, string) {
	for _, p := range Providers {
		pfx := p.Prefix + "/"
		if strings.HasPrefix(reqModel, pfx) {
			return p, strings.TrimPrefix(reqModel, pfx)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ms := range m.models {
		if ms.Healthy && (ms.ID == reqModel || ms.FullID == reqModel) {
			if meta, ok := MetaFor(ms.Provider); ok {
				return meta, ms.ID
			}
		}
	}
	if strings.Contains(strings.ToLower(reqModel), "gemini") {
		meta, _ := MetaFor(ProviderGoogle)
		return meta, reqModel
	}
	meta, _ := MetaFor(ProviderChatGPT)
	return meta, reqModel
}

func (m *Manager) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 10<<20))
	if err != nil {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large or unreadable")
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	reqModel, _ := payload["model"].(string)
	meta, upstreamModel := m.resolveTarget(reqModel)
	payload["model"] = upstreamModel
	outBody, _ := json.Marshal(payload)

	excluded := make(map[string]bool)
	var lastErr string
	lastStatus := http.StatusBadGateway

	for attempt := 0; attempt < 5; attempt++ {
		m.mu.Lock()
		ptrs := make([]*Account, len(m.store.cfg.Accounts))
		for i := range m.store.cfg.Accounts {
			ptrs[i] = &m.store.cfg.Accounts[i]
		}
		acct := m.rot.pick(meta.ID, ptrs, m.store.cfg.StickyMode, excluded)
		acctID, acctLabel, acctWorkspaceID, acctAuthType := "", "", "", AuthAPIKey
		if acct != nil {
			acctID, acctLabel, acctWorkspaceID, acctAuthType = acct.ID, acct.Label, acct.WorkspaceID, acct.EffectiveAuthType()
		}
		m.mu.Unlock()

		if acct == nil {
			break
		}
		excluded[acctID] = true

		bearerToken, tokErr := m.resolveBearerToken(acctID)
		if tokErr != nil {
			errMsg := tokErr.Error()
			lowErr := strings.ToLower(errMsg)
			if strings.Contains(lowErr, "not ready yet") {
				lastStatus = http.StatusServiceUnavailable
				lastErr = errMsg
				m.pushLog(fmt.Sprintf("[WARN] %s/%s token refresh not ready yet (rotating)", meta.Prefix, acctLabel))
				continue
			}
			m.mu.Lock()
			for i := range m.store.cfg.Accounts {
				if m.store.cfg.Accounts[i].ID == acctID {
					m.rot.markFailure(&m.store.cfg.Accounts[i], errMsg, 401)
					break
				}
			}
			m.mu.Unlock()
			lastStatus = http.StatusUnauthorized
			lastErr = errMsg
			m.pushLog(fmt.Sprintf("[WARN] %s/%s token error: %v (rotating)", meta.Prefix, acctLabel, tokErr))
			continue
		}

		isNativeGemini := useGeminiNative(meta, acctAuthType)
		isCodex := useCodexResponses(meta, acctAuthType)
		isChatGPTSIWC := useChatGPTResponses(meta, acctAuthType)
		isStream, _ := payload["stream"].(bool)

		if isChatGPTSIWC {
			m.mu.Lock()
			scopes := ""
			for i := range m.store.cfg.Accounts {
				if m.store.cfg.Accounts[i].ID == acctID {
					scopes = m.store.cfg.Accounts[i].Scopes
					break
				}
			}
			m.mu.Unlock()
			if scopes != "" && !hasScope(scopes, chatgptPlanScope) {
				lastStatus = http.StatusForbidden
				lastErr = "ChatGPT plan usage is not authorized. Click Re-auth and enable plan usage, or add an API Key."
				m.pushLog(fmt.Sprintf("[WARN] %s/%s missing plan usage scope (rotating)", meta.Prefix, acctLabel))
				continue
			}
		}

		var resp *http.Response
		switch {
		case isNativeGemini:
			resp, err = doGeminiNativeChat(r.Context(), m.client, meta, bearerToken, upstreamModel, payload, isStream)
		case isCodex:
			resp, err = doCodexResponsesChat(r.Context(), m.client, bearerToken, acctID, acctWorkspaceID, upstreamModel, payload)
		case isChatGPTSIWC:
			resp, err = doChatGPTResponsesChat(r.Context(), m.client, bearerToken, upstreamModel, payload)
		default:
			var upReq *http.Request
			upReq, err = http.NewRequestWithContext(r.Context(), http.MethodPost, strings.TrimRight(meta.BaseURL, "/")+"/chat/completions", bytes.NewReader(outBody))
			if err == nil {
				upReq.Header.Set("Authorization", "Bearer "+bearerToken)
				upReq.Header.Set("Content-Type", "application/json")
				resp, err = m.client.Do(upReq)
			}
		}
		if err != nil {
			m.mu.Lock()
			for i := range m.store.cfg.Accounts {
				if m.store.cfg.Accounts[i].ID == acctID {
					m.rot.markFailure(&m.store.cfg.Accounts[i], err.Error(), 0)
					break
				}
			}
			m.mu.Unlock()
			lastErr = err.Error()
			m.pushLog(fmt.Sprintf("[WARN] %s/%s network error: %v (rotating)", meta.Prefix, acctLabel, err))
			continue
		}

		// Rotate to the next account on rate limit / auth / transient server errors.
		if resp.StatusCode == 429 || resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode >= 500 {
			errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			code := ""
			msg := extractAPIErrorMessage(errBytes)
			if isChatGPTSIWC {
				code = extractAPIErrorCode(errBytes)
				msg = formatChatGPTErrorMessage(code, msg)
			}
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
			if isChatGPTSIWC && resp.StatusCode == http.StatusForbidden {
				switch code {
				case chatgptCodeUserNotElig, chatgptCodeRouteNotSupp, chatgptCodeScopeNotAuth, chatgptCodeInvalidAuthCtx:
					m.pushLog(fmt.Sprintf("[ERROR] %s/%s SIWC error (%s): %s", meta.Prefix, acctLabel, code, msg))
					errObj := map[string]any{"message": msg, "type": "upstream_error"}
					if code != "" {
						errObj["code"] = code
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(resp.StatusCode)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": errObj})
					return
				}
			}
			m.mu.Lock()
			for i := range m.store.cfg.Accounts {
				if m.store.cfg.Accounts[i].ID == acctID {
					m.rot.markFailure(&m.store.cfg.Accounts[i], fmt.Sprintf("HTTP %d", resp.StatusCode), resp.StatusCode)
					if isChatGPTSIWC && resp.StatusCode == http.StatusTooManyRequests && code == chatgptCodeUsageLimit {
						// Pause quota-exhausted ChatGPT accounts for the full cooldown window.
						m.store.cfg.Accounts[i].CooldownUntilMs = time.Now().Add(transientCooldownMax).UnixMilli()
					}
					if isCodex && resp.StatusCode == http.StatusTooManyRequests {
						m.store.cfg.Accounts[i].CooldownUntilMs = time.Now().Add(transientCooldownMax).UnixMilli()
					}
					break
				}
			}
			m.mu.Unlock()
			lastStatus = resp.StatusCode
			lastErr = msg
			m.pushLog(fmt.Sprintf("[WARN] %s/%s HTTP %d on %s (rotating)", meta.Prefix, acctLabel, resp.StatusCode, upstreamModel))
			continue
		}

		m.mu.Lock()
		for i := range m.store.cfg.Accounts {
			if m.store.cfg.Accounts[i].ID == acctID {
				m.rot.markSuccess(&m.store.cfg.Accounts[i], m.store.cfg.StickyMode)
				if isCodex {
					if qSum, qReached := parseCodexQuotaHeaders(resp.Header, m.store.cfg.Accounts[i].PlanType); qSum != "" {
						m.store.cfg.Accounts[i].QuotaSummary = qSum
						m.store.cfg.Accounts[i].QuotaLimitReached = qReached
						if qReached {
							m.store.cfg.Accounts[i].CooldownUntilMs = time.Now().Add(transientCooldownMax).UnixMilli()
						}
					}
				}
				break
			}
		}
		m.mu.Unlock()

		if isNativeGemini || isCodex || isChatGPTSIWC {
			if resp.StatusCode != http.StatusOK {
				errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
				_ = resp.Body.Close()
				code := ""
				msg := extractAPIErrorMessage(errBytes)
				if isChatGPTSIWC {
					code = extractAPIErrorCode(errBytes)
					msg = formatChatGPTErrorMessage(code, msg)
				}
				if msg == "" {
					msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
				}
				errObj := map[string]any{"message": msg, "type": "upstream_error"}
				if code != "" {
					errObj["code"] = code
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(resp.StatusCode)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": errObj})
				return
			}
			if isCodex || isChatGPTSIWC {
				if isStream {
					writeResponsesAsOpenAISSE(w, resp.Body, reqModel)
				} else if convErr := writeResponsesAsOpenAIJSON(w, resp.Body, reqModel); convErr != nil {
					_ = resp.Body.Close()
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadGateway)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error": map[string]any{"message": convErr.Error()},
					})
					return
				}
				_ = resp.Body.Close()
				mode := "siwc"
				if isCodex {
					mode = "codex"
				}
				m.pushLog(fmt.Sprintf("[OK] %s/%s (%s) → %s", meta.Prefix, acctLabel, mode, upstreamModel))
				return
			}
			if isStream {
				writeGeminiAsOpenAISSE(w, resp.Body, reqModel)
			} else if convErr := writeGeminiAsOpenAIJSON(w, resp.Body, reqModel); convErr != nil {
				_ = resp.Body.Close()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{"message": convErr.Error()},
				})
				return
			}
			_ = resp.Body.Close()
			m.pushLog(fmt.Sprintf("[OK] %s/%s (oauth) → %s", meta.Prefix, acctLabel, upstreamModel))
			return
		}

		// Stream or forward response transparently.
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Connection", "keep-alive")
		}
		w.WriteHeader(resp.StatusCode)
		if flusher, ok := w.(http.Flusher); ok {
			buf := make([]byte, 4096)
			for {
				n, readErr := resp.Body.Read(buf)
				if n > 0 {
					_, _ = w.Write(buf[:n])
					flusher.Flush()
				}
				if readErr != nil {
					break
				}
			}
		} else {
			_, _ = io.Copy(w, resp.Body)
		}
		_ = resp.Body.Close()
		m.pushLog(fmt.Sprintf("[OK] %s/%s → %s", meta.Prefix, acctLabel, upstreamModel))
		return
	}

	if lastErr == "" {
		lastErr = fmt.Sprintf("no enabled %s accounts configured", meta.Name)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(lastStatus)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"message": lastErr},
	})
}

package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type upstreamModelsResp struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

func isChatCandidate(modelID string) bool {
	low := strings.ToLower(modelID)
	skip := []string{
		"embedding", "embed-", "imagen", "tts", "whisper", "dall-e",
		"audio", "realtime", "moderation", "babbage", "davinci",
		"text-search", "aqa", "learnlm", "veo", "lyria", "robotics",
		"image", "nano-banana", "transcribe", "computer-use", "deep-research",
	}
	for _, s := range skip {
		if strings.Contains(low, s) {
			return false
		}
	}
	return strings.TrimSpace(modelID) != ""
}

func fetchProviderModelIDs(client *http.Client, meta ProviderMeta, authType AuthType, bearerToken string) ([]string, error) {
	return fetchProviderModelIDsWithWorkspace(client, meta, authType, bearerToken, "")
}

func fetchProviderModelIDsWithWorkspace(client *http.Client, meta ProviderMeta, authType AuthType, bearerToken, workspaceID string) ([]string, error) {
	if useGeminiNative(meta, authType) {
		return fetchGeminiNativeModelIDs(client, meta, bearerToken)
	}
	if useCodexResponses(meta, authType) {
		return fetchCodexModelIDs(client, bearerToken, workspaceID)
	}
	if useChatGPTResponses(meta, authType) {
		return fetchChatGPTModelIDs(client, bearerToken)
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(meta.BaseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("%s", formatHTTPError(resp.StatusCode, body))
	}
	var parsed upstreamModelsResp
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var ids []string
	for _, m := range parsed.Data {
		id := strings.TrimPrefix(m.ID, "models/")
		if !isChatCandidate(id) || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// probeModel sends a minimal 1-token chat request to confirm the model actually responds.
func probeModel(client *http.Client, meta ProviderMeta, authType AuthType, bearerToken, modelID string) (bool, int64, string) {
	if useGeminiNative(meta, authType) {
		return probeGeminiNativeModel(client, meta, bearerToken, modelID)
	}
	if useChatGPTResponses(meta, authType) {
		return probeChatGPTModel(client, bearerToken, modelID)
	}
	payload := map[string]any{
		"model":      modelID,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		"max_tokens": 1,
		"stream":     false,
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(meta.BaseURL, "/")+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return false, 0, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	req.Header.Set("Content-Type", "application/json")

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return false, latency, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return true, latency, ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return false, latency, formatHTTPError(resp.StatusCode, body)
}

func modelProbePriority(id string) int {
	low := strings.ToLower(id)
	switch {
	case low == "gemini-2.5-flash" || low == "gemini-2.5-pro" || low == "gemini-flash-latest" || low == "gemini-pro-latest":
		return 0
	case strings.HasPrefix(low, "gemini-"):
		return 1
	case strings.HasPrefix(low, "gpt-") || strings.HasPrefix(low, "o"):
		return 1
	default:
		return 2
	}
}

func (m *Manager) ProbeAll(onlyProvider ProviderID) {
	m.mu.Lock()
	if m.probing {
		m.mu.Unlock()
		return
	}
	m.probing = true
	if onlyProvider == "" {
		m.autoProbed = true
	}
	m.statusMsg = "Probing responding models..."
	m.mu.Unlock()
	m.notify()

	go func() {
		defer func() {
			m.mu.Lock()
			m.probing = false
			m.mu.Unlock()
			m.notify()
		}()

		client := &http.Client{Timeout: 12 * time.Second}
		var targets []ProviderMeta
		for _, p := range Providers {
			if onlyProvider == "" || p.ID == onlyProvider {
				targets = append(targets, p)
			}
		}

		for _, meta := range targets {
			m.mu.Lock()
			var accts []Account
			for _, a := range m.store.cfg.Accounts {
				if a.Provider == meta.ID && a.Enabled {
					accts = append(accts, a)
				}
			}
			m.mu.Unlock()

			if len(accts) == 0 {
				m.replaceProviderModels(meta.ID, nil)
				continue
			}

			m.pushLog(fmt.Sprintf("[INFO] [%s] Listing models across %d account(s)...", meta.Name, len(accts)))
			type probeTarget struct {
				acctID      string
				token       string
				workspaceID string
				authType    AuthType
			}
			targetsByModel := make(map[string]probeTarget)
			var candidateIDs []string
			for _, a := range accts {
				tok, tokErr := m.resolveBearerToken(a.ID)
				if tokErr != nil {
					m.pushLog(fmt.Sprintf("[WARN] [%s/%s] Auth error: %v", meta.Prefix, a.Label, tokErr))
					continue
				}
				at := a.EffectiveAuthType()
				ids, err := fetchProviderModelIDsWithWorkspace(client, meta, at, tok, a.WorkspaceID)
				if err != nil {
					m.pushLog(fmt.Sprintf("[WARN] [%s/%s] List models failed: %v", meta.Prefix, a.Label, err))
					continue
				}
				if useCodexResponses(meta, at) {
					if qSummary, qPlan, qReached, qErr := fetchCodexQuotaSummary(client, tok, a.WorkspaceID); qErr == nil && qSummary != "" {
						m.mu.Lock()
						for i := range m.store.cfg.Accounts {
							if m.store.cfg.Accounts[i].ID == a.ID {
								m.store.cfg.Accounts[i].QuotaSummary = qSummary
								m.store.cfg.Accounts[i].QuotaLimitReached = qReached
								if qPlan != "" {
									m.store.cfg.Accounts[i].PlanType = qPlan
								}
								if qReached {
									m.store.cfg.Accounts[i].CooldownUntilMs = time.Now().Add(transientCooldownMax).UnixMilli()
								}
								break
							}
						}
						m.mu.Unlock()
						m.pushLog(fmt.Sprintf("[INFO] [%s/%s] Quota: %s", meta.Prefix, a.Label, qSummary))
					}
				}
				for _, id := range ids {
					if _, exists := targetsByModel[id]; !exists {
						targetsByModel[id] = probeTarget{acctID: a.ID, token: tok, workspaceID: a.WorkspaceID, authType: at}
						candidateIDs = append(candidateIDs, id)
					}
				}
			}

			if len(candidateIDs) == 0 {
				m.replaceProviderModels(meta.ID, nil)
				m.pushLog(fmt.Sprintf("[WARN] [%s] No candidate models returned.", meta.Name))
				continue
			}

			sort.SliceStable(candidateIDs, func(i, j int) bool {
				pi, pj := modelProbePriority(candidateIDs[i]), modelProbePriority(candidateIDs[j])
				if pi != pj {
					return pi < pj
				}
				return candidateIDs[i] < candidateIDs[j]
			})

			// Probe up to 32 models concurrently (capped to avoid long stalls / excessive quota burn).
			if len(candidateIDs) > 32 {
				candidateIDs = candidateIDs[:32]
			}
			// For Codex OAuth accounts, trust the live /backend-api/codex/models entitlement list
			// instead of firing up to 32 LLM completion requests against a weekly-limited free plan.
			var results []ModelStatus
			var toProbe []string
			nowMs := time.Now().UnixMilli()
			for _, id := range candidateIDs {
				pt := targetsByModel[id]
				if useCodexResponses(meta, pt.authType) {
					ms := ModelStatus{
						ID:         id,
						FullID:     meta.Prefix + "/" + id,
						Provider:   meta.ID,
						Healthy:    true,
						LatencyMs:  0,
						ProbedAtMs: nowMs,
					}
					results = append(results, ms)
					m.upsertHealthyModel(ms)
				} else {
					toProbe = append(toProbe, id)
				}
			}

			if len(toProbe) > 0 {
				hasNative, hasChatGPT, hasCompat := false, false, false
				for _, id := range toProbe {
					switch {
					case useGeminiNative(meta, targetsByModel[id].authType):
						hasNative = true
					case useChatGPTResponses(meta, targetsByModel[id].authType):
						hasChatGPT = true
					default:
						hasCompat = true
					}
				}
				var modes []string
				if hasNative {
					modes = append(modes, "native Gemini API")
				}
				if hasChatGPT {
					modes = append(modes, "ChatGPT Responses API")
				}
				if hasCompat {
					modes = append(modes, "OpenAI-compat")
				}
				modeLabel := strings.Join(modes, " + ")
				m.pushLog(fmt.Sprintf("[INFO] [%s] Probing %d model(s) via %s...", meta.Name, len(toProbe), modeLabel))

				sem := make(chan struct{}, 4)
				var wg sync.WaitGroup
				var resMu sync.Mutex

				for _, id := range toProbe {
					pt := targetsByModel[id]
					wg.Add(1)
					go func(mid string, tgt probeTarget) {
						defer wg.Done()
						sem <- struct{}{}
						defer func() { <-sem }()
						ok, lat, errMsg := probeModel(client, meta, tgt.authType, tgt.token, mid)
						ms := ModelStatus{
							ID:         mid,
							FullID:     meta.Prefix + "/" + mid,
							Provider:   meta.ID,
							Healthy:    ok,
							LatencyMs:  lat,
							LastError:  errMsg,
							ProbedAtMs: nowMs,
						}
						resMu.Lock()
						results = append(results, ms)
						resMu.Unlock()
						if ok {
							// Publish healthy models immediately so /v1/models populates while remaining probes finish.
							m.upsertHealthyModel(ms)
							m.pushLog(fmt.Sprintf("[OK] %s/%s (%dms)", meta.Prefix, mid, lat))
						}
					}(id, pt)
				}
				wg.Wait()
			} else if len(results) > 0 {
				m.pushLog(fmt.Sprintf("[INFO] [%s] Loaded %d model(s) from Codex live catalog (0 quota used).", meta.Name, len(results)))
			}

			healthy := 0
			for _, r := range results {
				if r.Healthy {
					healthy++
				}
			}
			m.replaceProviderModels(meta.ID, results)
			m.pushLog(fmt.Sprintf("[INFO] [%s] %d/%d model(s) responding.", meta.Name, healthy, len(results)))
		}

		m.mu.Lock()
		healthyTotal := 0
		for _, ms := range m.models {
			if ms.Healthy {
				healthyTotal++
			}
		}
		m.statusMsg = fmt.Sprintf("Probe complete: %d responding model(s) active.", healthyTotal)
		m.mu.Unlock()
	}()
}

func (m *Manager) TestAccount(acctID string) {
	m.mu.Lock()
	var found *Account
	for i := range m.store.cfg.Accounts {
		if m.store.cfg.Accounts[i].ID == acctID {
			cp := m.store.cfg.Accounts[i]
			found = &cp
			break
		}
	}
	m.mu.Unlock()
	if found == nil {
		return
	}
	meta, ok := MetaFor(found.Provider)
	if !ok {
		return
	}
	m.pushLog(fmt.Sprintf("[INFO] Testing account '%s' (%s)...", found.Label, meta.Name))
	go func() {
		tok, err := m.resolveBearerToken(found.ID)
		var ids []string
		var qSummary, qPlan string
		var qReached bool
		if err == nil {
			client := &http.Client{Timeout: 10 * time.Second}
			at := found.EffectiveAuthType()
			ids, err = fetchProviderModelIDsWithWorkspace(client, meta, at, tok, found.WorkspaceID)
			if err == nil && useCodexResponses(meta, at) {
				if qs, qp, qr, qErr := fetchCodexQuotaSummary(client, tok, found.WorkspaceID); qErr == nil {
					qSummary, qPlan, qReached = qs, qp, qr
				}
			}
		}
		m.mu.Lock()
		for i := range m.store.cfg.Accounts {
			if m.store.cfg.Accounts[i].ID == acctID {
				if err != nil {
					m.rot.markFailure(&m.store.cfg.Accounts[i], err.Error(), 401)
				} else {
					m.rot.markSuccess(&m.store.cfg.Accounts[i], m.store.cfg.StickyMode)
					if qSummary != "" {
						m.store.cfg.Accounts[i].QuotaSummary = qSummary
					}
					if qPlan != "" {
						m.store.cfg.Accounts[i].PlanType = qPlan
					}
					m.store.cfg.Accounts[i].QuotaLimitReached = qReached
					if qReached {
						m.store.cfg.Accounts[i].CooldownUntilMs = time.Now().Add(transientCooldownMax).UnixMilli()
					}
				}
				break
			}
		}
		m.mu.Unlock()
		if err != nil {
			m.pushLog(fmt.Sprintf("[ERROR] Account '%s' failed: %v", found.Label, err))
		} else if qSummary != "" {
			m.pushLog(fmt.Sprintf("[OK] Account '%s' connected (%d models listed, %s).", found.Label, len(ids), qSummary))
		} else {
			m.pushLog(fmt.Sprintf("[OK] Account '%s' connected (%d models listed).", found.Label, len(ids)))
		}
	}()
}

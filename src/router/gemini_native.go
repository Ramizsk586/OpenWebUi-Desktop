package router

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type geminiModelsResp struct {
	Models []struct {
		Name                       string   `json:"name"`
		SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	} `json:"models"`
	NextPageToken string `json:"nextPageToken"`
}

type geminiPart struct {
	Text       string            `json:"text,omitempty"`
	Thought    bool              `json:"thought,omitempty"`
	InlineData *geminiInlineData `json:"inlineData,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenerateResp struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		TotalTokenCount      int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

// useGeminiNative reports whether requests for this provider/account must use
// the native Gemini REST API (OAuth 2.0 Bearer tokens are rejected by /v1beta/openai).
func useGeminiNative(meta ProviderMeta, authType AuthType) bool {
	return meta.ID == ProviderGoogle && authType == AuthOAuth && meta.NativeBaseURL != ""
}

func extractAPIErrorMessage(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}
	var obj struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(body, &obj) == nil {
		if obj.Error.Message != "" {
			return collapseWS(obj.Error.Message, 220)
		}
		if obj.Detail != "" {
			return collapseWS(obj.Detail, 220)
		}
	}
	var arr []struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &arr) == nil && len(arr) > 0 && arr[0].Error.Message != "" {
		return collapseWS(arr[0].Error.Message, 220)
	}
	return collapseWS(trimmed, 220)
}

func collapseWS(s string, maxLen int) string {
	out := strings.Join(strings.Fields(s), " ")
	if maxLen > 0 && len(out) > maxLen {
		return out[:maxLen] + "…"
	}
	return out
}

func formatHTTPError(statusCode int, body []byte) string {
	msg := extractAPIErrorMessage(body)
	if msg == "" {
		return fmt.Sprintf("HTTP %d", statusCode)
	}
	return fmt.Sprintf("HTTP %d: %s", statusCode, msg)
}

func supportsGenerateContent(methods []string) bool {
	for _, m := range methods {
		if m == "generateContent" {
			return true
		}
	}
	return false
}

func fetchGeminiNativeModelIDs(client *http.Client, meta ProviderMeta, bearerToken string) ([]string, error) {
	base := strings.TrimRight(meta.NativeBaseURL, "/")
	seen := make(map[string]bool)
	var ids []string
	pageToken := ""

	for page := 0; page < 3; page++ {
		u := base + "/models?pageSize=100"
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+bearerToken)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s", formatHTTPError(resp.StatusCode, body))
		}
		var parsed geminiModelsResp
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		for _, m := range parsed.Models {
			if len(m.SupportedGenerationMethods) > 0 && !supportsGenerateContent(m.SupportedGenerationMethods) {
				continue
			}
			id := strings.TrimPrefix(m.Name, "models/")
			if !isChatCandidate(id) || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if parsed.NextPageToken == "" {
			break
		}
		pageToken = parsed.NextPageToken
	}
	return ids, nil
}

func probeGeminiNativeModel(client *http.Client, meta ProviderMeta, bearerToken, modelID string) (bool, int64, string) {
	payload := map[string]any{
		"contents": []geminiContent{
			{Role: "user", Parts: []geminiPart{{Text: "ping"}}},
		},
		"generationConfig": map[string]any{
			"maxOutputTokens": 1,
		},
	}
	b, _ := json.Marshal(payload)
	u := fmt.Sprintf("%s/models/%s:generateContent", strings.TrimRight(meta.NativeBaseURL, "/"), url.PathEscape(modelID))
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(b))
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
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		return true, latency, ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return false, latency, formatHTTPError(resp.StatusCode, body)
}

func parseDataURIImage(rawURL string) *geminiInlineData {
	if !strings.HasPrefix(rawURL, "data:") {
		return nil
	}
	rest := strings.TrimPrefix(rawURL, "data:")
	semi := strings.Index(rest, ";base64,")
	if semi <= 0 {
		return nil
	}
	mime := rest[:semi]
	data := rest[semi+len(";base64,"):]
	if mime == "" || data == "" {
		return nil
	}
	return &geminiInlineData{MimeType: mime, Data: data}
}

func extractOpenAIParts(content any) []geminiPart {
	switch v := content.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []geminiPart{{Text: v}}
	case []any:
		var parts []geminiPart
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			t, _ := m["type"].(string)
			switch t {
			case "text":
				if txt, ok := m["text"].(string); ok && txt != "" {
					parts = append(parts, geminiPart{Text: txt})
				}
			case "image_url":
				if imgObj, ok := m["image_url"].(map[string]any); ok {
					if u, ok := imgObj["url"].(string); ok {
						if inline := parseDataURIImage(u); inline != nil {
							parts = append(parts, geminiPart{InlineData: inline})
						}
					}
				}
			}
		}
		return parts
	default:
		return nil
	}
}

func convertOpenAIToGeminiReq(payload map[string]any) ([]byte, error) {
	rawMsgs, _ := payload["messages"].([]any)
	var sysParts []geminiPart
	var contents []geminiContent

	for _, rm := range rawMsgs {
		msg, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		parts := extractOpenAIParts(msg["content"])
		if len(parts) == 0 {
			continue
		}
		switch role {
		case "system", "developer":
			sysParts = append(sysParts, parts...)
		case "assistant":
			if len(contents) > 0 && contents[len(contents)-1].Role == "model" {
				contents[len(contents)-1].Parts = append(contents[len(contents)-1].Parts, parts...)
			} else {
				contents = append(contents, geminiContent{Role: "model", Parts: parts})
			}
		default:
			if len(contents) > 0 && contents[len(contents)-1].Role == "user" {
				contents[len(contents)-1].Parts = append(contents[len(contents)-1].Parts, parts...)
			} else {
				contents = append(contents, geminiContent{Role: "user", Parts: parts})
			}
		}
	}

	if len(contents) == 0 {
		return nil, fmt.Errorf("no messages provided")
	}

	reqBody := map[string]any{
		"contents": contents,
	}
	if len(sysParts) > 0 {
		reqBody["systemInstruction"] = map[string]any{"parts": sysParts}
	}

	genCfg := map[string]any{}
	if temp, ok := payload["temperature"].(float64); ok {
		genCfg["temperature"] = temp
	}
	if topP, ok := payload["top_p"].(float64); ok {
		genCfg["topP"] = topP
	}
	if mt, ok := payload["max_tokens"].(float64); ok && mt > 0 {
		genCfg["maxOutputTokens"] = int(mt)
	} else if mt, ok := payload["max_completion_tokens"].(float64); ok && mt > 0 {
		genCfg["maxOutputTokens"] = int(mt)
	}
	switch s := payload["stop"].(type) {
	case string:
		if s != "" {
			genCfg["stopSequences"] = []string{s}
		}
	case []any:
		var stops []string
		for _, item := range s {
			if st, ok := item.(string); ok && st != "" {
				stops = append(stops, st)
			}
		}
		if len(stops) > 0 {
			genCfg["stopSequences"] = stops
		}
	}
	if len(genCfg) > 0 {
		reqBody["generationConfig"] = genCfg
	}
	return json.Marshal(reqBody)
}

func geminiFinishToOpenAI(reason string) string {
	switch reason {
	case "STOP":
		return "stop"
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII":
		return "content_filter"
	default:
		return "stop"
	}
}

func doGeminiNativeChat(ctx context.Context, client *http.Client, meta ProviderMeta, bearerToken, modelID string, payload map[string]any, stream bool) (*http.Response, error) {
	body, err := convertOpenAIToGeminiReq(payload)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(meta.NativeBaseURL, "/")
	escapedModel := url.PathEscape(modelID)
	endpoint := fmt.Sprintf("%s/models/%s:generateContent", base, escapedModel)
	if stream {
		endpoint = fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", base, escapedModel)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	req.Header.Set("Content-Type", "application/json")
	return client.Do(req)
}

func writeGeminiAsOpenAIJSON(w http.ResponseWriter, body io.Reader, modelID string) error {
	raw, err := io.ReadAll(io.LimitReader(body, 16<<20))
	if err != nil {
		return err
	}
	var parsed geminiGenerateResp
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	var contentBuf, reasonBuf strings.Builder
	finish := "stop"
	if len(parsed.Candidates) > 0 {
		cand := parsed.Candidates[0]
		if cand.FinishReason != "" {
			finish = geminiFinishToOpenAI(cand.FinishReason)
		}
		for _, p := range cand.Content.Parts {
			if p.Text == "" {
				continue
			}
			if p.Thought {
				reasonBuf.WriteString(p.Text)
			} else {
				contentBuf.WriteString(p.Text)
			}
		}
	}
	msg := map[string]any{
		"role":    "assistant",
		"content": contentBuf.String(),
	}
	if reasonBuf.Len() > 0 {
		msg["reasoning_content"] = reasonBuf.String()
	}
	out := map[string]any{
		"id":      fmt.Sprintf("chatcmpl-gemini-%d", time.Now().UnixNano()),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   modelID,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       msg,
				"finish_reason": finish,
			},
		},
	}
	if parsed.UsageMetadata != nil {
		out["usage"] = map[string]any{
			"prompt_tokens":     parsed.UsageMetadata.PromptTokenCount,
			"completion_tokens": parsed.UsageMetadata.CandidatesTokenCount,
			"total_tokens":      parsed.UsageMetadata.TotalTokenCount,
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(out)
}

func writeGeminiAsOpenAISSE(w http.ResponseWriter, body io.Reader, modelID string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	id := fmt.Sprintf("chatcmpl-gemini-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	sentRole := false
	finishReason := "stop"

	emitChunk := func(delta map[string]any, finish any) {
		chunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   modelID,
			"choices": []map[string]any{
				{
					"index":         0,
					"delta":         delta,
					"finish_reason": finish,
				},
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
		var parsed geminiGenerateResp
		if err := json.Unmarshal([]byte(data), &parsed); err != nil {
			continue
		}
		if len(parsed.Candidates) == 0 {
			continue
		}
		cand := parsed.Candidates[0]
		if cand.FinishReason != "" {
			finishReason = geminiFinishToOpenAI(cand.FinishReason)
		}
		var textBuf, reasonBuf strings.Builder
		for _, p := range cand.Content.Parts {
			if p.Text == "" {
				continue
			}
			if p.Thought {
				reasonBuf.WriteString(p.Text)
			} else {
				textBuf.WriteString(p.Text)
			}
		}
		if textBuf.Len() == 0 && reasonBuf.Len() == 0 {
			continue
		}
		delta := map[string]any{}
		if !sentRole {
			delta["role"] = "assistant"
			sentRole = true
		}
		if reasonBuf.Len() > 0 {
			delta["reasoning_content"] = reasonBuf.String()
		}
		if textBuf.Len() > 0 {
			delta["content"] = textBuf.String()
		}
		emitChunk(delta, nil)
	}

	emitChunk(map[string]any{}, finishReason)
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
}

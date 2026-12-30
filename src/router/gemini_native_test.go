package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtractAPIErrorMessage(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"object", `{"error":{"code":400,"message":"Request contains an invalid argument."}}`, "Request contains an invalid argument."},
		{"array", `[{"error":{"code":401,"message":"Unauthenticated request."}}]`, "Unauthenticated request."},
		{"multiline", "  bad\n\tresponse   here  ", "bad response here"},
	}
	for _, tc := range cases {
		if got := extractAPIErrorMessage([]byte(tc.body)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestConvertOpenAIToGeminiReq(t *testing.T) {
	payload := map[string]any{
		"messages": []any{
			map[string]any{"role": "system", "content": "Be concise."},
			map[string]any{"role": "user", "content": "Hello"},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "Look"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
			}},
			map[string]any{"role": "assistant", "content": "Hi!"},
		},
		"temperature": 0.3,
		"max_tokens":  float64(64),
		"stop":        []any{"END"},
	}
	raw, err := convertOpenAIToGeminiReq(payload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got struct {
		SystemInstruction struct {
			Parts []geminiPart `json:"parts"`
		} `json:"systemInstruction"`
		Contents         []geminiContent `json:"contents"`
		GenerationConfig map[string]any  `json:"generationConfig"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if len(got.SystemInstruction.Parts) != 1 || got.SystemInstruction.Parts[0].Text != "Be concise." {
		t.Fatalf("unexpected systemInstruction: %+v", got.SystemInstruction)
	}
	if len(got.Contents) != 2 {
		t.Fatalf("expected 2 merged turns, got %d: %+v", len(got.Contents), got.Contents)
	}
	if got.Contents[0].Role != "user" || len(got.Contents[0].Parts) != 3 || got.Contents[0].Parts[2].InlineData == nil {
		t.Fatalf("unexpected merged user turn: %+v", got.Contents[0])
	}
	if got.Contents[1].Role != "model" || got.Contents[1].Parts[0].Text != "Hi!" {
		t.Fatalf("unexpected model turn: %+v", got.Contents[1])
	}
	if got.GenerationConfig["maxOutputTokens"] != float64(64) {
		t.Fatalf("unexpected maxOutputTokens: %v", got.GenerationConfig["maxOutputTokens"])
	}
}

func TestWriteGeminiAsOpenAIJSONAndSSE(t *testing.T) {
	raw := `{"candidates":[{"content":{"parts":[{"text":"hmm","thought":true},{"text":"Hello world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`

	rec := httptest.NewRecorder()
	if err := writeGeminiAsOpenAIJSON(rec, strings.NewReader(raw), "google/gemini-2.5-flash"); err != nil {
		t.Fatalf("json conv failed: %v", err)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"content":"Hello world"`) || !strings.Contains(rec.Body.String(), `"reasoning_content":"hmm"`) {
		t.Fatalf("unexpected json response: %d %s", rec.Code, rec.Body.String())
	}

	sseIn := "data: " + raw + "\n\n"
	sseRec := httptest.NewRecorder()
	writeGeminiAsOpenAISSE(sseRec, strings.NewReader(sseIn), "google/gemini-2.5-flash")
	out := sseRec.Body.String()
	if !strings.Contains(out, `"content":"Hello world"`) || !strings.Contains(out, `"finish_reason":"stop"`) || !strings.Contains(out, "data: [DONE]") {
		t.Fatalf("unexpected sse output: %s", out)
	}
}

func TestFetchAndProbeGeminiNative(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/models":
			if r.URL.Query().Get("pageToken") == "" {
				_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-flash","supportedGenerationMethods":["generateContent"]},{"name":"models/text-embedding-004","supportedGenerationMethods":["embedContent"]},{"name":"models/gemini-2.5-flash-tts","supportedGenerationMethods":["generateContent"]}],"nextPageToken":"p2"}`))
			} else {
				_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro","supportedGenerationMethods":["generateContent"]}]}`))
			}
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/models/gemini-2.5-flash:generateContent":
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"pong"}]},"finishReason":"MAX_TOKENS"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	meta := ProviderMeta{ID: ProviderGoogle, NativeBaseURL: srv.URL + "/v1beta"}
	ids, err := fetchGeminiNativeModelIDs(srv.Client(), meta, "tok-123")
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	if strings.Join(ids, ",") != "gemini-2.5-flash,gemini-2.5-pro" {
		t.Fatalf("unexpected model ids: %v", ids)
	}
	ok, _, errMsg := probeGeminiNativeModel(srv.Client(), meta, "tok-123", "gemini-2.5-flash")
	if !ok || errMsg != "" {
		t.Fatalf("probe failed: ok=%v err=%s", ok, errMsg)
	}
}

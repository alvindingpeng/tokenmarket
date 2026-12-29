package relay

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestGeminiTranslateAndConvert(t *testing.T) {
	gemReq := `{
		"systemInstruction": {"parts": [{"text": "You are helpful."}]},
		"contents": [
			{"role": "user", "parts": [{"text": "What is the weather in Tokyo?"}]}
		],
		"generationConfig": {
			"temperature": 0.2,
			"maxOutputTokens": 256,
			"responseMimeType": "application/json"
		},
		"tools": [{
			"functionDeclarations": [{
				"name": "get_weather",
				"description": "Lookup weather",
				"parameters": {"type": "object", "properties": {"city": {"type": "string"}}}
			}]
		}]
	}`
	openAIBody, err := translateGeminiToOpenAI("gemini-2.5-flash", []byte(gemReq), false)
	if err != nil {
		t.Fatalf("translateGeminiToOpenAI: %v", err)
	}
	if got := gjson.GetBytes(openAIBody, "model").String(); got != "gemini-2.5-flash" {
		t.Fatalf("model = %q", got)
	}
	if got := gjson.GetBytes(openAIBody, "messages.0.role").String(); got != "system" {
		t.Fatalf("messages[0].role = %q", got)
	}
	if got := gjson.GetBytes(openAIBody, "messages.1.role").String(); got != "user" {
		t.Fatalf("messages[1].role = %q", got)
	}
	if got := gjson.GetBytes(openAIBody, "max_tokens").Int(); got != 256 {
		t.Fatalf("max_tokens = %d", got)
	}
	if got := gjson.GetBytes(openAIBody, "response_format.type").String(); got != "json_object" {
		t.Fatalf("response_format.type = %q", got)
	}
	if got := gjson.GetBytes(openAIBody, "tools.0.function.name").String(); got != "get_weather" {
		t.Fatalf("tool name = %q", got)
	}

	openAIResp := `{
		"id": "chatcmpl-1",
		"model": "gemini-2.5-flash",
		"choices": [{
			"message": {
				"role": "assistant",
				"content": "Checking weather.",
				"tool_calls": [{
					"id": "call_1",
					"type": "function",
					"function": {"name": "get_weather", "arguments": "{\"city\":\"Tokyo\"}"}
				}]
			},
			"finish_reason": "tool_calls"
		}],
		"usage": {"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20}
	}`
	gemResp, err := convertOpenAICompletionToGemini([]byte(openAIResp))
	if err != nil {
		t.Fatalf("convertOpenAICompletionToGemini: %v", err)
	}
	if got := gjson.GetBytes(gemResp, "candidates.0.content.parts.0.text").String(); got != "Checking weather." {
		t.Fatalf("text = %q", got)
	}
	if got := gjson.GetBytes(gemResp, "candidates.0.content.parts.1.functionCall.name").String(); got != "get_weather" {
		t.Fatalf("functionCall.name = %q", got)
	}
	if got := gjson.GetBytes(gemResp, "candidates.0.finishReason").String(); got != "STOP" {
		t.Fatalf("finishReason = %q", got)
	}
	if got := gjson.GetBytes(gemResp, "usageMetadata.totalTokenCount").Int(); got != 20 {
		t.Fatalf("totalTokenCount = %d", got)
	}
}

func TestGeminiStreamAndCountTokensHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/v1/messages/count_tokens", CountMessagesTokens())
	r.GET("/v1beta/models", GeminiListModels())
	r.POST("/v1beta/models/*action", GeminiModelsAction())

	// Anthropic count_tokens
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", bytes.NewBufferString(`{"model":"claude-sonnet-4","system":"Be brief","messages":[{"role":"user","content":"Hello world"}]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("count_tokens status=%d body=%s", w.Code, w.Body.String())
	}
	if gjson.GetBytes(w.Body.Bytes(), "input_tokens").Int() < 1 {
		t.Fatalf("expected positive input_tokens, got %s", w.Body.String())
	}

	// Gemini countTokens
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-flash:countTokens", bytes.NewBufferString(`{"contents":[{"role":"user","parts":[{"text":"你好世界 hello"}]}]}`))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("gemini countTokens status=%d body=%s", w2.Code, w2.Body.String())
	}
	if gjson.GetBytes(w2.Body.Bytes(), "totalTokens").Int() < 1 {
		t.Fatalf("expected positive totalTokens, got %s", w2.Body.String())
	}

	// Gemini SSE stream conversion helper
	chunk, ok := convertOpenAIChunkToGemini([]byte(`{"choices":[{"delta":{"content":"Hi"},"finish_reason":null}]}`))
	if !ok || !strings.Contains(string(chunk), `"text":"Hi"`) {
		t.Fatalf("unexpected chunk conversion: ok=%v body=%s", ok, string(chunk))
	}

	// Direct handler test with fake upstream forwarder
	fakeForward := func(sub *gin.Context) {
		sub.Header("Content-Type", "text/event-stream")
		sub.Header("X-Switchyard-Channel", "test-ch")
		sub.Status(http.StatusOK)
		_, _ = sub.Writer.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\n"))
		_, _ = sub.Writer.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}}\n\n"))
		_, _ = sub.Writer.Write([]byte("data: [DONE]\n\n"))
	}
	sr := gin.New()
	sr.POST("/v1beta/models/*action", func(c *gin.Context) {
		modelName, _, _ := parseGeminiAction(c.Param("action"))
		handleGeminiGenerate(c, fakeForward, modelName, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`), true)
	})
	sw := httptest.NewRecorder()
	sreq := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse", nil)
	sr.ServeHTTP(sw, sreq)
	if sw.Code != http.StatusOK || !strings.Contains(sw.Body.String(), "data: ") || !strings.Contains(sw.Body.String(), `"text":"Hello"`) {
		t.Fatalf("stream SSE failed: code=%d body=%s", sw.Code, sw.Body.String())
	}
	if sw.Header().Get("X-Switchyard-Channel") != "test-ch" {
		t.Fatalf("missing X-Switchyard-Channel header")
	}
	var parsed map[string]any
	firstLine := strings.TrimPrefix(strings.Split(strings.TrimSpace(sw.Body.String()), "\n")[0], "data: ")
	if err := json.Unmarshal([]byte(firstLine), &parsed); err != nil {
		t.Fatalf("invalid SSE JSON: %v (%s)", err, firstLine)
	}
}

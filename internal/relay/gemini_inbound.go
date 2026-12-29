package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/gin-gonic/gin"
	"github.com/looplj/axonhub/llm"
	"github.com/tidwall/gjson"
)

func geminiErrorJSON(c *gin.Context, status int, message, statusText string) {
	if statusText == "" {
		switch status {
		case http.StatusBadRequest:
			statusText = "INVALID_ARGUMENT"
		case http.StatusUnauthorized:
			statusText = "UNAUTHENTICATED"
		case http.StatusForbidden:
			statusText = "PERMISSION_DENIED"
		case http.StatusNotFound:
			statusText = "NOT_FOUND"
		case http.StatusTooManyRequests:
			statusText = "RESOURCE_EXHAUSTED"
		default:
			statusText = "INTERNAL"
		}
	}
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    status,
			"message": message,
			"status":  statusText,
		},
	})
}

// GeminiListModels handles GET /v1beta/models in Google Generative AI format.
func GeminiListModels() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		models := op.GroupListModel(model.Scope{ID: userID, Role: model.RoleUser})
		if allowedModels, ok := c.Get("supported_models"); ok {
			if allowedList, _ := allowedModels.([]string); len(allowedList) > 0 {
				filtered := make([]string, 0, len(models))
				for _, m := range models {
					if slices.Contains(allowedList, m) {
						filtered = append(filtered, m)
					}
				}
				models = filtered
			}
		}
		items := make([]gin.H, 0, len(models))
		for _, name := range models {
			items = append(items, gin.H{
				"name":                       "models/" + name,
				"displayName":                name,
				"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent", "countTokens"},
			})
		}
		c.JSON(http.StatusOK, gin.H{"models": items})
	}
}

func parseGeminiAction(rawAction string) (modelName, method string, ok bool) {
	action := strings.TrimPrefix(rawAction, "/")
	action = strings.TrimPrefix(action, "models/")
	idx := strings.LastIndex(action, ":")
	if idx <= 0 || idx == len(action)-1 {
		return "", "", false
	}
	modelName = strings.TrimSpace(action[:idx])
	method = strings.TrimSpace(action[idx+1:])
	if modelName == "" || method == "" {
		return "", "", false
	}
	return modelName, method, true
}

// GeminiModelsAction handles POST /v1beta/models/*action for:
//   - :countTokens
//   - :generateContent
//   - :streamGenerateContent (SSE when ?alt=sse, or JSON array stream otherwise)
func GeminiModelsAction() gin.HandlerFunc {
	chatForward := Forward(llm.APIFormatOpenAIChatCompletion)
	return func(c *gin.Context) {
		modelName, method, ok := parseGeminiAction(c.Param("action"))
		if !ok {
			geminiErrorJSON(c, http.StatusBadRequest, "invalid model action path; expected /v1beta/models/{model}:{method}", "INVALID_ARGUMENT")
			return
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 64<<20))
		if err != nil {
			geminiErrorJSON(c, http.StatusBadRequest, "failed to read request body", "INVALID_ARGUMENT")
			return
		}
		if len(bytes.TrimSpace(body)) == 0 || !gjson.ValidBytes(body) {
			geminiErrorJSON(c, http.StatusBadRequest, "invalid JSON request body", "INVALID_ARGUMENT")
			return
		}

		switch method {
		case "countTokens":
			tokens := EstimateRequestInputTokens(body)
			if tokens < 1 {
				tokens = 1
			}
			c.JSON(http.StatusOK, gin.H{"totalTokens": tokens})
			return
		case "generateContent":
			handleGeminiGenerate(c, chatForward, modelName, body, false)
			return
		case "streamGenerateContent":
			handleGeminiGenerate(c, chatForward, modelName, body, true)
			return
		default:
			geminiErrorJSON(c, http.StatusNotFound, fmt.Sprintf("unsupported Gemini method %q", method), "NOT_FOUND")
			return
		}
	}
}

func translateGeminiToOpenAI(modelName string, body []byte, streaming bool) ([]byte, error) {
	var messages []map[string]any

	// systemInstruction / system_instruction
	sysInst := gjson.GetBytes(body, "systemInstruction")
	if !sysInst.Exists() {
		sysInst = gjson.GetBytes(body, "system_instruction")
	}
	if sysInst.Exists() {
		var sysTexts []string
		sysInst.Get("parts").ForEach(func(_, p gjson.Result) bool {
			if t := p.Get("text"); t.Type == gjson.String && t.String() != "" {
				sysTexts = append(sysTexts, t.String())
			}
			return true
		})
		if len(sysTexts) > 0 {
			messages = append(messages, map[string]any{
				"role":    "system",
				"content": strings.Join(sysTexts, "\n"),
			})
		}
	}

	contents := gjson.GetBytes(body, "contents")
	if contents.IsArray() {
		contents.ForEach(func(_, item gjson.Result) bool {
			role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
			if role == "model" {
				role = "assistant"
			} else if role == "" {
				role = "user"
			}

			var contentParts []map[string]any
			var toolCalls []map[string]any
			var toolResponses []map[string]any
			hasMedia := false
			var textOnly []string

			item.Get("parts").ForEach(func(_, p gjson.Result) bool {
				if txt := p.Get("text"); txt.Type == gjson.String {
					textOnly = append(textOnly, txt.String())
					contentParts = append(contentParts, map[string]any{"type": "text", "text": txt.String()})
				}
				inline := p.Get("inlineData")
				if !inline.Exists() {
					inline = p.Get("inline_data")
				}
				if inline.Exists() {
					mime := inline.Get("mimeType").String()
					if mime == "" {
						mime = inline.Get("mime_type").String()
					}
					if mime == "" {
						mime = "application/octet-stream"
					}
					data := inline.Get("data").String()
					if data != "" {
						hasMedia = true
						contentParts = append(contentParts, map[string]any{
							"type":      "image_url",
							"image_url": map[string]any{"url": "data:" + mime + ";base64," + data},
						})
					}
				}
				if fc := p.Get("functionCall"); fc.Exists() {
					name := fc.Get("name").String()
					args := fc.Get("args").Raw
					if args == "" {
						args = "{}"
					}
					callID := fc.Get("id").String()
					if callID == "" {
						callID = "call_" + name
					}
					toolCalls = append(toolCalls, map[string]any{
						"id":   callID,
						"type": "function",
						"function": map[string]any{
							"name":      name,
							"arguments": args,
						},
					})
				}
				if fr := p.Get("functionResponse"); fr.Exists() {
					name := fr.Get("name").String()
					respRaw := fr.Get("response").Raw
					if respRaw == "" {
						respRaw = "{}"
					}
					callID := fr.Get("id").String()
					if callID == "" {
						callID = "call_" + name
					}
					toolResponses = append(toolResponses, map[string]any{
						"role":         "tool",
						"tool_call_id": callID,
						"content":      respRaw,
					})
				}
				return true
			})

			if len(toolResponses) > 0 {
				messages = append(messages, toolResponses...)
				if len(contentParts) == 0 && len(toolCalls) == 0 {
					return true
				}
			}

			msg := map[string]any{"role": role}
			if hasMedia {
				msg["content"] = contentParts
			} else if len(textOnly) > 0 {
				msg["content"] = strings.Join(textOnly, "\n")
			} else if len(toolCalls) > 0 {
				msg["content"] = ""
			} else {
				return true
			}
			if len(toolCalls) > 0 {
				msg["tool_calls"] = toolCalls
			}
			messages = append(messages, msg)
			return true
		})
	}

	if len(messages) == 0 {
		return nil, fmt.Errorf("contents is required and must contain at least one message")
	}

	payload := map[string]any{
		"model":    modelName,
		"messages": messages,
		"stream":   streaming,
	}
	if streaming {
		payload["stream_options"] = map[string]any{"include_usage": true}
	}

	if cfg := gjson.GetBytes(body, "generationConfig"); cfg.Exists() {
		applyGeminiGenerationConfig(payload, cfg)
	} else if cfg := gjson.GetBytes(body, "generation_config"); cfg.Exists() {
		applyGeminiGenerationConfig(payload, cfg)
	}

	if tools := gjson.GetBytes(body, "tools"); tools.IsArray() {
		var openAITools []map[string]any
		tools.ForEach(func(_, tool gjson.Result) bool {
			decls := tool.Get("functionDeclarations")
			if !decls.Exists() {
				decls = tool.Get("function_declarations")
			}
			decls.ForEach(func(_, fn gjson.Result) bool {
				name := fn.Get("name").String()
				if name == "" {
					return true
				}
				spec := map[string]any{"name": name}
				if d := fn.Get("description").String(); d != "" {
					spec["description"] = d
				}
				if params := fn.Get("parameters"); params.Exists() {
					var pObj any
					if json.Unmarshal([]byte(params.Raw), &pObj) == nil {
						spec["parameters"] = pObj
					}
				}
				openAITools = append(openAITools, map[string]any{"type": "function", "function": spec})
				return true
			})
			return true
		})
		if len(openAITools) > 0 {
			payload["tools"] = openAITools
		}
	}

	return json.Marshal(payload)
}

func applyGeminiGenerationConfig(payload map[string]any, cfg gjson.Result) {
	if v := cfg.Get("temperature"); v.Exists() {
		payload["temperature"] = v.Float()
	}
	if v := cfg.Get("topP"); v.Exists() {
		payload["top_p"] = v.Float()
	}
	if v := cfg.Get("maxOutputTokens"); v.Exists() && v.Int() > 0 {
		payload["max_tokens"] = v.Int()
	}
	if v := cfg.Get("stopSequences"); v.IsArray() {
		var stops []string
		v.ForEach(func(_, s gjson.Result) bool {
			if s.String() != "" {
				stops = append(stops, s.String())
			}
			return true
		})
		if len(stops) > 0 {
			payload["stop"] = stops
		}
	}
	if v := cfg.Get("responseMimeType"); v.String() == "application/json" {
		payload["response_format"] = map[string]any{"type": "json_object"}
	}
}

func mapFinishReasonToGemini(reason string) string {
	switch reason {
	case "stop", "tool_calls", "function_call":
		return "STOP"
	case "length":
		return "MAX_TOKENS"
	case "content_filter":
		return "SAFETY"
	default:
		return ""
	}
}

func convertOpenAICompletionToGemini(openAIBody []byte) ([]byte, error) {
	if !gjson.ValidBytes(openAIBody) {
		return nil, fmt.Errorf("invalid upstream OpenAI response")
	}
	var parts []map[string]any
	choice := gjson.GetBytes(openAIBody, "choices.0")
	if choice.Exists() {
		msg := choice.Get("message")
		if content := msg.Get("content"); content.Type == gjson.String && content.String() != "" {
			parts = append(parts, map[string]any{"text": content.String()})
		}
		if tcs := msg.Get("tool_calls"); tcs.IsArray() {
			tcs.ForEach(func(_, tc gjson.Result) bool {
				fn := tc.Get("function")
				var args any = map[string]any{}
				if rawArgs := fn.Get("arguments").String(); rawArgs != "" {
					_ = json.Unmarshal([]byte(rawArgs), &args)
				}
				fc := map[string]any{
					"name": fn.Get("name").String(),
					"args": args,
				}
				if id := tc.Get("id").String(); id != "" {
					fc["id"] = id
				}
				parts = append(parts, map[string]any{"functionCall": fc})
				return true
			})
		}
	}
	if len(parts) == 0 {
		parts = append(parts, map[string]any{"text": ""})
	}
	candidate := map[string]any{
		"content": map[string]any{
			"role":  "model",
			"parts": parts,
		},
		"index": 0,
	}
	if fr := mapFinishReasonToGemini(choice.Get("finish_reason").String()); fr != "" {
		candidate["finishReason"] = fr
	}
	resp := map[string]any{
		"candidates": []any{candidate},
	}
	if usage := gjson.GetBytes(openAIBody, "usage"); usage.Exists() {
		promptTok := usage.Get("prompt_tokens").Int()
		compTok := usage.Get("completion_tokens").Int()
		totalTok := usage.Get("total_tokens").Int()
		if totalTok == 0 {
			totalTok = promptTok + compTok
		}
		resp["usageMetadata"] = map[string]any{
			"promptTokenCount":     promptTok,
			"candidatesTokenCount": compTok,
			"totalTokenCount":      totalTok,
		}
	}
	if mv := gjson.GetBytes(openAIBody, "model").String(); mv != "" {
		resp["modelVersion"] = mv
	}
	return json.Marshal(resp)
}

func convertOpenAIChunkToGemini(chunkJSON []byte) ([]byte, bool) {
	if !gjson.ValidBytes(chunkJSON) {
		return nil, false
	}
	var parts []map[string]any
	choice := gjson.GetBytes(chunkJSON, "choices.0")
	finishReason := ""
	if choice.Exists() {
		delta := choice.Get("delta")
		if content := delta.Get("content"); content.Type == gjson.String && content.String() != "" {
			parts = append(parts, map[string]any{"text": content.String()})
		}
		if tcs := delta.Get("tool_calls"); tcs.IsArray() {
			tcs.ForEach(func(_, tc gjson.Result) bool {
				fn := tc.Get("function")
				name := fn.Get("name").String()
				if name != "" {
					var args any = map[string]any{}
					if rawArgs := fn.Get("arguments").String(); rawArgs != "" {
						_ = json.Unmarshal([]byte(rawArgs), &args)
					}
					parts = append(parts, map[string]any{"functionCall": map[string]any{"name": name, "args": args}})
				}
				return true
			})
		}
		finishReason = mapFinishReasonToGemini(choice.Get("finish_reason").String())
	}
	usage := gjson.GetBytes(chunkJSON, "usage")
	if len(parts) == 0 && finishReason == "" && !usage.Exists() {
		return nil, false
	}
	resp := map[string]any{}
	if len(parts) > 0 || finishReason != "" {
		cand := map[string]any{"index": 0}
		if len(parts) > 0 {
			cand["content"] = map[string]any{"role": "model", "parts": parts}
		}
		if finishReason != "" {
			cand["finishReason"] = finishReason
		}
		resp["candidates"] = []any{cand}
	}
	if usage.Exists() {
		p := usage.Get("prompt_tokens").Int()
		o := usage.Get("completion_tokens").Int()
		t := usage.Get("total_tokens").Int()
		if t == 0 {
			t = p + o
		}
		resp["usageMetadata"] = map[string]any{
			"promptTokenCount":     p,
			"candidatesTokenCount": o,
			"totalTokenCount":      t,
		}
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return nil, false
	}
	return out, true
}

func cloneContextWithRequest(src *gin.Context, body []byte, writer gin.ResponseWriter) *gin.Context {
	req := src.Request.Clone(src.Request.Context())
	req.Method = http.MethodPost
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header = src.Request.Header.Clone()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Del("Content-Length")
	req.Header.Del("Content-Encoding")

	sub, _ := gin.CreateTestContext(writer)
	sub.Request = req
	if src.Keys != nil {
		sub.Keys = make(map[any]any, len(src.Keys))
		for k, v := range src.Keys {
			sub.Keys[k] = v
		}
	}
	return sub
}

func copySwitchyardHeaders(dst, src http.Header) {
	for _, h := range []string{
		"X-Request-Id",
		"X-Cache",
		"X-Switchyard-Channel",
		"X-Switchyard-Model",
		"X-Switchyard-Cost",
		"X-Switchyard-Cache-Saved",
		"X-Switchyard-Price-Input",
		"X-Switchyard-Price-Output",
		"X-Switchyard-Prompt",
		"X-Switchyard-Compacted",
		"X-Switchyard-Tokens-Before",
		"X-Switchyard-Tokens-After",
		"X-Switchyard-Compact-Strategy",
	} {
		if v := src.Get(h); v != "" {
			dst.Set(h, v)
		}
	}
}

func handleGeminiGenerate(c *gin.Context, chatForward gin.HandlerFunc, modelName string, body []byte, streaming bool) {
	openAIBody, err := translateGeminiToOpenAI(modelName, body, streaming)
	if err != nil {
		geminiErrorJSON(c, http.StatusBadRequest, err.Error(), "INVALID_ARGUMENT")
		return
	}

	if !streaming {
		rec := httptest.NewRecorder()
		sub, _ := gin.CreateTestContext(rec)
		req := c.Request.Clone(c.Request.Context())
		req.Method = http.MethodPost
		req.Body = io.NopCloser(bytes.NewReader(openAIBody))
		req.ContentLength = int64(len(openAIBody))
		req.Header = c.Request.Header.Clone()
		req.Header.Set("Content-Type", "application/json")
		req.Header.Del("Content-Length")
		req.Header.Del("Content-Encoding")
		sub.Request = req
		if c.Keys != nil {
			sub.Keys = make(map[any]any, len(c.Keys))
			for k, v := range c.Keys {
				sub.Keys[k] = v
			}
		}
		chatForward(sub)
		copySwitchyardHeaders(c.Writer.Header(), rec.Header())
		if rec.Code >= http.StatusBadRequest {
			msg := gjson.GetBytes(rec.Body.Bytes(), "error.message").String()
			if msg == "" {
				msg = strings.TrimSpace(rec.Body.String())
			}
			geminiErrorJSON(c, rec.Code, msg, "")
			return
		}
		gemBody, convErr := convertOpenAICompletionToGemini(rec.Body.Bytes())
		if convErr != nil {
			geminiErrorJSON(c, http.StatusBadGateway, convErr.Error(), "INTERNAL")
			return
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", gemBody)
		return
	}

	sseMode := strings.EqualFold(c.Query("alt"), "sse")
	pr, pw := io.Pipe()
	recWriter := &pipeGinWriter{
		header: make(http.Header),
		pipe:   pw,
	}
	recWriter.status.Store(http.StatusOK)
	sub := cloneContextWithRequest(c, openAIBody, recWriter)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer pw.Close()
		chatForward(sub)
	}()

	reader := bufio.NewReader(pr)
	flusher, _ := c.Writer.(http.Flusher)
	headersSent := false
	arrayItemCount := 0
	var errBuf bytes.Buffer

	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			if recWriter.Status() >= http.StatusBadRequest {
				errBuf.WriteString(line)
			} else {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "data:") {
					data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
					if data != "" && data != "[DONE]" {
						if gemChunk, ok := convertOpenAIChunkToGemini([]byte(data)); ok {
							if !headersSent {
								copySwitchyardHeaders(c.Writer.Header(), recWriter.header)
								c.Header("X-Accel-Buffering", "no")
								c.Header("Cache-Control", "no-cache")
								if sseMode {
									c.Header("Content-Type", "text/event-stream; charset=utf-8")
									c.Status(http.StatusOK)
								} else {
									c.Header("Content-Type", "application/json; charset=utf-8")
									c.Status(http.StatusOK)
									_, _ = c.Writer.Write([]byte("["))
								}
								headersSent = true
							}
							if sseMode {
								_, _ = c.Writer.Write([]byte("data: "))
								_, _ = c.Writer.Write(gemChunk)
								_, _ = c.Writer.Write([]byte("\r\n\r\n"))
							} else {
								if arrayItemCount > 0 {
									_, _ = c.Writer.Write([]byte(","))
								}
								_, _ = c.Writer.Write(gemChunk)
								arrayItemCount++
							}
							if flusher != nil {
								flusher.Flush()
							}
						}
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	<-done
	copySwitchyardHeaders(c.Writer.Header(), recWriter.header)
	if !headersSent {
		if recWriter.Status() >= http.StatusBadRequest {
			msg := gjson.GetBytes(errBuf.Bytes(), "error.message").String()
			if msg == "" {
				msg = strings.TrimSpace(errBuf.String())
			}
			geminiErrorJSON(c, recWriter.Status(), msg, "")
			return
		}
		if sseMode {
			c.Data(http.StatusOK, "text/event-stream; charset=utf-8", nil)
		} else {
			c.Data(http.StatusOK, "application/json; charset=utf-8", []byte("[]"))
		}
		return
	}
	if !sseMode {
		_, _ = c.Writer.Write([]byte("]"))
		if flusher != nil {
			flusher.Flush()
		}
	}
}

type pipeGinWriter struct {
	header      http.Header
	status      atomic.Int32
	wroteHeader atomic.Bool
	pipe        *io.PipeWriter
}

func (w *pipeGinWriter) Header() http.Header  { return w.header }
func (w *pipeGinWriter) WriteHeader(code int) { w.status.Store(int32(code)); w.wroteHeader.Store(true) }
func (w *pipeGinWriter) WriteHeaderNow()      { w.wroteHeader.Store(true) }
func (w *pipeGinWriter) Status() int          { return int(w.status.Load()) }
func (w *pipeGinWriter) Size() int            { return 0 }
func (w *pipeGinWriter) Written() bool        { return w.wroteHeader.Load() }
func (w *pipeGinWriter) Flush()               {}
func (w *pipeGinWriter) CloseNotify() <-chan bool {
	return make(chan bool)
}
func (w *pipeGinWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, fmt.Errorf("hijack not supported")
}
func (w *pipeGinWriter) Pusher() http.Pusher { return nil }
func (w *pipeGinWriter) Write(p []byte) (int, error) {
	w.wroteHeader.Store(true)
	return w.pipe.Write(p)
}
func (w *pipeGinWriter) WriteString(s string) (int, error) {
	w.wroteHeader.Store(true)
	return w.pipe.Write([]byte(s))
}

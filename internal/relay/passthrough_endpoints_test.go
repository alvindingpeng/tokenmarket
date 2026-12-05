package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/gin-gonic/gin"
)

func TestForwardEmbeddingAndBilling(t *testing.T) {
	var seenPath string
	var seenModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(body, &parsed)
		seenModel, _ = parsed["model"].(string)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":12,"total_tokens":12}}`))
	}))
	defer srv.Close()

	env := newRelayGroup(t, srv.URL, model.ProtocolOpenAIEmbedding, model.MediaKindText, 1,
		model.DefaultGroupRelayConfigForMode(model.GroupModeFailover))

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"`+env.group+`","input":"hello world"}`))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Set("api_key_user_id", int(env.userID))
	c.Set("api_key_id", 0)

	ForwardEmbedding()(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if seenPath != "/v1/embeddings" {
		t.Fatalf("expected upstream path /v1/embeddings, got %q", seenPath)
	}
	grant, gErr := op.ChannelGrantForRouting(env.grantIDs[0])
	if gErr != nil || grant.ChannelModel == nil {
		t.Fatalf("load grant: %v", gErr)
	}
	if seenModel != grant.ChannelModel.Name {
		t.Fatalf("expected rewritten upstream model %q, got %q", grant.ChannelModel.Name, seenModel)
	}
	if !strings.Contains(w.Body.String(), `"embedding"`) {
		t.Fatalf("unexpected response body: %s", w.Body.String())
	}
}

func TestForwardAudioSpeechBinary(t *testing.T) {
	var seenPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ID3-FAKE-MP3-BYTES"))
	}))
	defer srv.Close()

	env := newRelayGroup(t, srv.URL, model.ProtocolOpenAIAudio, model.MediaKindText, 1,
		model.DefaultGroupRelayConfigForMode(model.GroupModeFailover))

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(`{"model":"`+env.group+`","input":"Hello Switchyard","voice":"alloy"}`))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Set("api_key_user_id", int(env.userID))
	c.Set("api_key_id", 0)

	ForwardAudioSpeech()(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if seenPath != "/v1/audio/speech" {
		t.Fatalf("expected /v1/audio/speech, got %q", seenPath)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "audio/mpeg") {
		t.Fatalf("expected audio/mpeg content-type, got %q", ct)
	}
	if w.Body.String() != "ID3-FAKE-MP3-BYTES" {
		t.Fatalf("unexpected binary payload: %q", w.Body.String())
	}
}

func TestForwardAudioTranscriptionMultipart(t *testing.T) {
	var seenPath string
	var seenModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		_ = r.ParseMultipartForm(1 << 20)
		seenModel = r.FormValue("model")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"text":"hello world","duration":3.5}`))
	}))
	defer srv.Close()

	env := newRelayGroup(t, srv.URL, model.ProtocolOpenAIAudio, model.MediaKindText, 1,
		model.DefaultGroupRelayConfigForMode(model.GroupModeFailover))

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("model", env.group)
	part, _ := writer.CreateFormFile("file", "sample.mp3")
	_, _ = part.Write([]byte("fake-audio"))
	_ = writer.Close()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	c.Set("api_key_user_id", int(env.userID))
	c.Set("api_key_id", 0)

	ForwardAudioTranscription()(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if seenPath != "/v1/audio/transcriptions" {
		t.Fatalf("expected /v1/audio/transcriptions, got %q", seenPath)
	}
	grant, gErr := op.ChannelGrantForRouting(env.grantIDs[0])
	if gErr != nil || grant.ChannelModel == nil {
		t.Fatalf("load grant: %v", gErr)
	}
	if seenModel != grant.ChannelModel.Name {
		t.Fatalf("expected rewritten multipart model %q, got %q", grant.ChannelModel.Name, seenModel)
	}
	if !strings.Contains(w.Body.String(), "hello world") {
		t.Fatalf("unexpected response body: %s", w.Body.String())
	}
}

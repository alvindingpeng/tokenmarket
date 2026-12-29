package relay

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestApplyPromptTemplate(t *testing.T) {
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "prompt.db"), false); err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	temp := 0.3
	tpl, err := op.PromptTemplateCreate(context.Background(), 7, op.PromptTemplateInput{
		Slug:         "translator",
		Name:         "Translator",
		SystemPrompt: "Translate all inputs into {{lang}} concisely.",
		UserTemplate: "Text: {{text}}",
		DefaultModel: "gpt-4o-mini",
		Temperature:  &temp,
		MaxTokens:    512,
	})
	if err != nil {
		t.Fatalf("PromptTemplateCreate: %v", err)
	}
	if len(tpl.Variables) != 2 || tpl.Variables[0] != "lang" || tpl.Variables[1] != "text" {
		t.Fatalf("unexpected variables: %#v", tpl.Variables)
	}

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set("api_key_user_id", 7)

	in := []byte(`{"prompt_id":"translator","prompt_variables":{"lang":"Japanese","text":"Good morning"}}`)
	out, err := ApplyPromptTemplate(c, in, model.ProtocolOpenAIChatCompletion)
	if err != nil {
		t.Fatalf("ApplyPromptTemplate: %v", err)
	}
	if gjson.GetBytes(out, "prompt_id").Exists() || gjson.GetBytes(out, "prompt_variables").Exists() {
		t.Fatalf("expected prompt_id and prompt_variables stripped: %s", string(out))
	}
	if got := gjson.GetBytes(out, "model").String(); got != "gpt-4o-mini" {
		t.Fatalf("model = %q", got)
	}
	if got := gjson.GetBytes(out, "messages.0.content").String(); got != "Translate all inputs into Japanese concisely." {
		t.Fatalf("system = %q", got)
	}
	if got := gjson.GetBytes(out, "messages.1.content").String(); got != "Text: Good morning" {
		t.Fatalf("user = %q", got)
	}
	if got := gjson.GetBytes(out, "max_tokens").Int(); got != 512 {
		t.Fatalf("max_tokens = %d", got)
	}
	if hdr := rec.Header().Get("X-Switchyard-Prompt"); hdr != "translator@v1" {
		t.Fatalf("X-Switchyard-Prompt = %q", hdr)
	}
}

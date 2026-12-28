package relay

import (
	"context"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
)

func TestEstimateTokensHeuristic(t *testing.T) {
	if got := EstimateTextTokens(""); got != 0 {
		t.Fatalf("empty text should be 0, got %d", got)
	}
	en := EstimateTextTokens("Hello world, this is a simple token estimate test.")
	if en < 8 || en > 20 {
		t.Fatalf("unexpected english estimate: %d", en)
	}
	cn := EstimateTextTokens("你好世界这是一个中文估算测试")
	if cn < 15 {
		t.Fatalf("expected CJK tokens >= 15, got %d", cn)
	}

	reqBody := []byte(`{"messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"Hello 你好"}]}`)
	if in := EstimateRequestInputTokens(reqBody); in < 15 {
		t.Fatalf("expected input estimate >= 15, got %d", in)
	}

	respBody := `{"choices":[{"message":{"role":"assistant","content":"Sure, here is a helpful answer."}}]}`
	if out := EstimateResponseOutputTokens(respBody); out < 5 {
		t.Fatalf("expected output estimate >= 5, got %d", out)
	}
}

func TestSucceededRequestWithoutUsageUsesEstimatedFallback(t *testing.T) {
	usageMissingTestDB(t)
	_ = op.SettingUpsert(model.SettingKeyUsageEstimateFallback, "true")

	user := model.User{Username: "est-user", Password: "secret", Role: model.RoleUser, Status: model.StatusActive, Balance: 10}
	if err := db.GetDB().Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	request := newRequestState(context.Background(), "gpt-test", "", 1, model.ProtocolOpenAIChatCompletion, "", 0, user.ID, "127.0.0.1", "", 60)
	request.setEstimatedInputTokens(EstimateRequestInputTokens([]byte(`{"messages":[{"role":"user","content":"Explain Aho-Corasick algorithm"}]}`)))
	reservationID, err := op.BillingReserve(user.ID, request.ID, 1.0)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	request.SetReservation(reservationID)
	request.targetOwnerID = user.ID
	request.targetKind = model.MediaKindText
	request.targetSupplyPrice = model.LLMPrice{Input: 10, Output: 20}

	request.markSucceeded(`{"choices":[{"message":{"content":"Aho-Corasick is a multi-pattern string matching algorithm."}}]}`, nil)

	if request.UsageSource != "estimated" {
		t.Fatalf("expected UsageSource=estimated, got %q", request.UsageSource)
	}
	var rec model.BillingRecord
	if err := db.GetDB().Where("request_id = ?", request.ID).First(&rec).Error; err != nil {
		t.Fatalf("expected billing record for estimated fallback: %v", err)
	}
	if rec.UsageSource != "estimated" || rec.UserCost <= 0 || rec.InputToken <= 0 || rec.OutputToken <= 0 {
		t.Fatalf("unexpected estimated billing record: %+v", rec)
	}
}

package op

import (
	"context"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestRelayFileAndBatchLifecycle(t *testing.T) {
	user, _ := billingTestSetup(t, "batch-user", 50)
	relayFilesRootOverride = t.TempDir()
	defer func() { relayFilesRootOverride = "" }()
	ctx := context.Background()

	payload := []byte("{\"custom_id\":\"r1\",\"method\":\"POST\",\"url\":\"/v1/chat/completions\",\"body\":{\"model\":\"gpt-4o\",\"messages\":[]}}\n")
	f, err := RelayFileSave(ctx, user.ID, 0, "input.jsonl", "batch", payload)
	if err != nil {
		t.Fatalf("RelayFileSave: %v", err)
	}
	got, err := RelayFileGet(ctx, user.ID, 0, f.ID)
	if err != nil || got.Bytes != int64(len(payload)) {
		t.Fatalf("RelayFileGet failed: %+v err=%v", got, err)
	}
	b, err := RelayBatchCreate(ctx, user.ID, 0, 1, f.ID, "/v1/chat/completions", "24h")
	if err != nil {
		t.Fatalf("RelayBatchCreate: %v", err)
	}
	if b.DiscountRatio != 0.5 || b.Status != model.BatchStatusValidating {
		t.Fatalf("unexpected batch: %+v", b)
	}
	cancelled, err := RelayBatchCancel(ctx, user.ID, 0, b.ID)
	if err != nil || cancelled.Status != model.BatchStatusCancelled {
		t.Fatalf("RelayBatchCancel failed: %+v err=%v", cancelled, err)
	}
	if err := RelayFileDelete(ctx, user.ID, 0, f.ID); err != nil {
		t.Fatalf("RelayFileDelete: %v", err)
	}
}

package op

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestMCPGatewayCRUDToolSyncAndBilling(t *testing.T) {
	payer, _ := billingTestSetup(t, "mcp-payer", 5)
	ctx := context.Background()
	_ = userRefreshCache(ctx)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"search","description":"Search docs"}]}}`))
	}))
	defer srv.Close()

	mcpSrv, err := MCPServerCreate(ctx, MCPServerInput{
		Name:         "Docs Search",
		Slug:         "docs-search",
		EndpointURL:  srv.URL,
		AuthType:     model.MCPAuthBearer,
		AuthSecret:   "secret-123",
		PricePerCall: 0.5,
		Enabled:      true,
		Public:       true,
	})
	if err != nil {
		t.Fatalf("MCPServerCreate: %v", err)
	}
	synced, err := MCPServerSyncTools(ctx, mcpSrv.ID)
	if err != nil || len(synced.Tools) != 1 || synced.Tools[0].Name != "search" {
		t.Fatalf("MCPServerSyncTools failed: tools=%+v err=%v", synced.Tools, err)
	}

	if err := MCPCheckBalance(ctx, payer.ID, 0, mcpSrv.PricePerCall); err != nil {
		t.Fatalf("MCPCheckBalance: %v", err)
	}
	billed, err := MCPChargeAndLog(ctx, payer.ID, 0, 1, synced, "tools/call", "search", 200, 35, "")
	if err != nil || math.Abs(billed-0.5) > 1e-6 {
		t.Fatalf("MCPChargeAndLog: billed=%f err=%v", billed, err)
	}
	if math.Abs(billingTestState(t, payer.ID).Balance-4.5) > 1e-6 {
		t.Fatalf("balance = %f, want 4.5", billingTestState(t, payer.ID).Balance)
	}

	logs, err := MCPCallLogList(ctx, payer.ID, false, 10)
	if err != nil || len(logs) != 1 || logs[0].ToolName != "search" {
		t.Fatalf("MCPCallLogList: %+v err=%v", logs, err)
	}

	if err := MCPServerDelete(ctx, mcpSrv.ID); err != nil {
		t.Fatalf("MCPServerDelete: %v", err)
	}
}

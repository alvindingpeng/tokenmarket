package op

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestQuotaPackLifecycleAndReconciliation(t *testing.T) {
	payer, owner := billingTestSetup(t, "pack-payer", 50)
	ctx := context.Background()

	plan, err := QuotaPackPlanCreate(ctx, QuotaPackPlanInput{
		Name:          "Starter Monthly",
		Description:   "20 USD pack for 30 days",
		Price:         15,
		QuotaAmount:   20,
		DurationDays:  30,
		DailyLimit:    10,
		AllowedModels: []string{"gpt-4o"},
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("QuotaPackPlanCreate: %v", err)
	}

	pack, err := QuotaPackPurchase(ctx, payer.ID, plan.ID)
	if err != nil {
		t.Fatalf("QuotaPackPurchase: %v", err)
	}
	if math.Abs(billingTestState(t, payer.ID).Balance-35) > 1e-6 {
		t.Fatalf("balance after purchase = %f, want 35", billingTestState(t, payer.ID).Balance)
	}

	// 1) Reserve 6 for gpt-4o: covered 100% by pack (walletHold = 0).
	reqID1 := uint64(1001)
	resID1, err := BillingReserveForModel(payer.ID, reqID1, 6, "gpt-4o")
	if err != nil {
		t.Fatalf("BillingReserveForModel 1: %v", err)
	}
	var res1 model.BalanceReservation
	if err := db.GetDB().First(&res1, resID1).Error; err != nil {
		t.Fatalf("load res1: %v", err)
	}
	if res1.PackID != pack.ID || math.Abs(res1.PackAmount-6) > 1e-6 || math.Abs(res1.Amount) > 1e-6 {
		t.Fatalf("unexpected res1 split: %+v", res1)
	}

	// Settle actual cost = 4 -> pack usage becomes 4, wallet balance untouched (still 35).
	rec1 := billingTestRecord(payer, owner, reqID1, 4, 3, 100)
	rec1.GroupModel = "gpt-4o"
	if err := BillingSettle(resID1, rec1); err != nil {
		t.Fatalf("BillingSettle 1: %v", err)
	}
	if math.Abs(billingTestState(t, payer.ID).Balance-35) > 1e-6 {
		t.Fatalf("wallet balance should stay 35 when covered by pack, got %f", billingTestState(t, payer.ID).Balance)
	}
	var packAfter1 model.UserQuotaPack
	_ = db.GetDB().First(&packAfter1, pack.ID).Error
	if math.Abs(packAfter1.UsedQuota-4) > 1e-6 || math.Abs(packAfter1.DailyUsed-4) > 1e-6 {
		t.Fatalf("pack usage after settle 1 = %+v", packAfter1)
	}

	// 2) Reserve 8 for gpt-4o: daily limit remaining is 10-4=6, so pack holds 6 and wallet holds 2.
	reqID2 := uint64(1002)
	resID2, err := BillingReserveForModel(payer.ID, reqID2, 8, "gpt-4o")
	if err != nil {
		t.Fatalf("BillingReserveForModel 2: %v", err)
	}
	// Release resID2 without usage -> pack daily usage returns to 4, wallet frozen returns to 0.
	if err := BillingRelease(resID2); err != nil {
		t.Fatalf("BillingRelease 2: %v", err)
	}
	_ = db.GetDB().First(&packAfter1, pack.ID).Error
	if math.Abs(packAfter1.UsedQuota-4) > 1e-6 || math.Abs(packAfter1.DailyUsed-4) > 1e-6 {
		t.Fatalf("pack usage after release should revert to 4, got %+v", packAfter1)
	}

	// 3) Model outside allowed_models falls back to wallet balance cleanly.
	reqID3 := uint64(1003)
	resID3, err := BillingReserveForModel(payer.ID, reqID3, 5, "claude-sonnet")
	if err != nil {
		t.Fatalf("BillingReserveForModel 3: %v", err)
	}
	rec3 := billingTestRecord(payer, owner, reqID3, 5, 4, 200)
	rec3.GroupModel = "claude-sonnet"
	if err := BillingSettle(resID3, rec3); err != nil {
		t.Fatalf("BillingSettle 3: %v", err)
	}
	if math.Abs(billingTestState(t, payer.ID).Balance-30) > 1e-6 {
		t.Fatalf("wallet balance after non-pack call = %f, want 30", billingTestState(t, payer.ID).Balance)
	}

	// 4) Daily financial reconciliation remains balanced!
	reconcile, err := ReconcileDay(ctx, time.Now())
	if err != nil {
		t.Fatalf("ReconcileDay: %v", err)
	}
	if reconcile.Status != model.ReconcileStatusBalanced {
		t.Fatalf("reconcile status = %q, want balanced (%+v)", reconcile.Status, reconcile)
	}
}

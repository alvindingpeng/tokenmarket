package op

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestCreditLimitSubscriptionAndInvoice(t *testing.T) {
	payer, owner := billingTestSetup(t, "ent-payer", 10)
	ctx := context.Background()
	_ = userRefreshCache(ctx)

	// 1) Credit limit allows spending into negative balance up to -credit_limit
	if err := UserUpdateCreditLimit(payer.ID, 15); err != nil {
		t.Fatalf("UserUpdateCreditLimit: %v", err)
	}
	resID, err := BillingReserveForModel(payer.ID, 7001, 20, "gpt-4o")
	if err != nil {
		t.Fatalf("reserve within balance+credit_limit failed: %v", err)
	}
	if _, err := BillingReserveForModel(payer.ID, 7002, 10, "gpt-4o"); err == nil {
		t.Fatalf("reserve exceeding balance+credit_limit must fail")
	}
	rec := billingTestRecord(payer, owner, 7001, 18, 12, 200)
	rec.GroupModel = "gpt-4o"
	if err := billingSettleApply(ctx, resID, rec); err != nil {
		t.Fatalf("billingSettleApply: %v", err)
	}
	if math.Abs(billingTestState(t, payer.ID).Balance-(-8)) > 1e-6 {
		t.Fatalf("balance = %f, want -8", billingTestState(t, payer.ID).Balance)
	}

	// 2) Subscription plan grants tier and discount ratio
	plan, err := QuotaPackPlanCreate(ctx, QuotaPackPlanInput{
		Name:          "Pro Monthly",
		Price:         0,
		QuotaAmount:   50,
		DurationDays:  30,
		DiscountRatio: 0.85,
		GrantTier:     string(model.TierPro),
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("QuotaPackPlanCreate: %v", err)
	}
	if _, err := QuotaPackPurchase(ctx, payer.ID, plan.ID); err != nil {
		t.Fatalf("QuotaPackPurchase: %v", err)
	}
	uAfter, _ := UserGetByID(payer.ID)
	if uAfter.Tier != model.TierPro {
		t.Fatalf("tier = %s, want pro", uAfter.Tier)
	}
	if disc := ActiveSubscriptionDiscount(ctx, payer.ID); math.Abs(disc-0.85) > 1e-6 {
		t.Fatalf("discount = %f, want 0.85", disc)
	}

	// 3) Monthly statement aggregates usage accurately
	stmt, err := BuildMonthlyStatement(ctx, payer.ID, 0, time.Now().Format("2006-01"))
	if err != nil {
		t.Fatalf("BuildMonthlyStatement: %v", err)
	}
	if stmt.TotalReqs != 1 || math.Abs(stmt.TotalSpent-18) > 1e-6 || len(stmt.Lines) != 1 {
		t.Fatalf("unexpected statement: %+v", stmt)
	}
}

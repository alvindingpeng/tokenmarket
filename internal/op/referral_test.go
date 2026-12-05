package op

import (
	"context"
	"math"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

func TestReferralBindAndCommissionIdempotent(t *testing.T) {
	inviter, _ := billingTestSetup(t, "inviter", 0)
	if err := SettingUpsert(model.SettingKeyReferralEnabled, "true"); err != nil {
		t.Fatalf("enable referral: %v", err)
	}
	if err := SettingUpsert(model.SettingKeyReferralRegisterBonus, "2.5"); err != nil {
		t.Fatalf("set register bonus: %v", err)
	}
	if err := SettingUpsert(model.SettingKeyReferralCommissionRate, "0.10"); err != nil {
		t.Fatalf("set commission rate: %v", err)
	}
	if err := SettingUpsert(model.SettingKeyReferralCommissionCap, "5"); err != nil {
		t.Fatalf("set commission cap: %v", err)
	}

	code, err := EnsureUserInviteCode(inviter.ID)
	if err != nil || len(code) != 8 {
		t.Fatalf("EnsureUserInviteCode = %q, err=%v", code, err)
	}

	invitee, err := UserCreate("invitee1", "invitee1@example.com", "password123", model.RoleUser, model.StatusActive)
	if err != nil {
		t.Fatalf("create invitee: %v", err)
	}
	if err := ReferralBindOnRegister(invitee.ID, code); err != nil {
		t.Fatalf("ReferralBindOnRegister: %v", err)
	}
	// Repeating bind should be a safe no-op.
	if err := ReferralBindOnRegister(invitee.ID, code); err != nil {
		t.Fatalf("second ReferralBindOnRegister: %v", err)
	}

	freshInvitee := billingTestState(t, invitee.ID)
	if freshInvitee.InvitedBy != inviter.ID {
		t.Fatalf("invited_by = %d, want %d", freshInvitee.InvitedBy, inviter.ID)
	}
	if math.Abs(freshInvitee.Balance-2.5) > 1e-6 {
		t.Fatalf("invitee signup bonus balance = %f, want 2.5", freshInvitee.Balance)
	}

	// Recharge 100 USD -> 10% = 10 USD, capped at 5 USD; second call with same orderNo must not double pay.
	for i := range 2 {
		var creditedID uint
		if err := db.GetDB().Transaction(func(tx *gorm.DB) error {
			var txErr error
			creditedID, txErr = ReferralCreditOnRechargeTx(tx, invitee.ID, "ORD-REF-1", 100)
			return txErr
		}); err != nil {
			t.Fatalf("ReferralCreditOnRechargeTx: %v", err)
		}
		if i == 0 && creditedID != inviter.ID {
			t.Fatalf("first creditedID = %d, want %d", creditedID, inviter.ID)
		}
		if i == 1 && creditedID != 0 {
			t.Fatalf("duplicate creditedID = %d, want 0", creditedID)
		}
	}

	freshInviter := billingTestState(t, inviter.ID)
	if math.Abs(freshInviter.Balance-5.0) > 1e-6 {
		t.Fatalf("inviter commission balance = %f, want 5.0", freshInviter.Balance)
	}

	summary, err := ReferralSummaryForUser(context.Background(), inviter.ID)
	if err != nil {
		t.Fatalf("ReferralSummaryForUser: %v", err)
	}
	if summary.InvitedCount != 1 || math.Abs(summary.TotalEarned-5.0) > 1e-6 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
}

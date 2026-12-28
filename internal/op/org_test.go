package op

import (
	"context"
	"math"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestOrgRBACTransferAndBilling(t *testing.T) {
	owner, supplier := billingTestSetup(t, "org-owner", 100)
	dev, err := UserCreate("org-dev", "dev@example.com", "pass12345", model.RoleUser, model.StatusActive)
	if err != nil {
		t.Fatalf("UserCreate dev: %v", err)
	}
	ctx := context.Background()

	org, err := OrgCreate(ctx, owner.ID, "Team Alpha", "Core AI team", nil)
	if err != nil {
		t.Fatalf("OrgCreate: %v", err)
	}
	if !OrgCanManageAPIKeys(ctx, owner.ID, org.ID) {
		t.Fatalf("owner must be allowed to manage org API keys")
	}

	// Add developer
	if _, err := OrgAddMember(ctx, org.ID, owner.ID, false, "org-dev", model.OrgRoleDeveloper); err != nil {
		t.Fatalf("OrgAddMember: %v", err)
	}
	if !OrgCanManageAPIKeys(ctx, dev.ID, org.ID) || OrgCanViewBilling(ctx, dev.ID, org.ID) {
		t.Fatalf("unexpected developer permissions")
	}

	// Protecting last owner
	if err := OrgRemoveMember(ctx, org.ID, owner.ID, false, owner.ID); err == nil {
		t.Fatalf("expected removing last owner to fail")
	}
	if err := OrgUpdateMemberRole(ctx, org.ID, owner.ID, false, owner.ID, model.OrgRoleViewer); err == nil {
		t.Fatalf("expected demoting last owner to fail")
	}

	// Atomic transfer from personal wallet to org
	if _, err := OrgTransferFromPersonal(ctx, org.ID, owner.ID, 40); err != nil {
		t.Fatalf("OrgTransferFromPersonal: %v", err)
	}
	if math.Abs(billingTestState(t, owner.ID).Balance-60) > 1e-6 {
		t.Fatalf("owner balance = %f, want 60", billingTestState(t, owner.ID).Balance)
	}
	orgAfter, _ := OrgGet(ctx, org.ID)
	if math.Abs(orgAfter.Balance-40) > 1e-6 {
		t.Fatalf("org balance = %f, want 40", orgAfter.Balance)
	}

	// Over-transfer rejected
	if _, err := OrgTransferFromPersonal(ctx, org.ID, owner.ID, 999); err == nil {
		t.Fatalf("expected insufficient balance on transfer")
	}

	// Org-scoped reserve & settle with credit limit
	limit := 20.0
	if _, err := OrgAdminAdjust(ctx, org.ID, 0, &limit); err != nil {
		t.Fatalf("OrgAdminAdjust: %v", err)
	}
	resID, err := BillingReserveForModelOrg(dev.ID, org.ID, 9001, 50, "gpt-4o")
	if err != nil {
		t.Fatalf("org reserve within balance+credit_limit failed: %v", err)
	}
	rec := billingTestRecord(dev, supplier, 9001, 45, 30, 100)
	if err := billingSettleApply(ctx, resID, rec); err != nil {
		t.Fatalf("org settle failed: %v", err)
	}
	orgFinal, _ := OrgGet(ctx, org.ID)
	if math.Abs(orgFinal.Balance-(-5)) > 1e-6 {
		t.Fatalf("org balance = %f, want -5", orgFinal.Balance)
	}
}

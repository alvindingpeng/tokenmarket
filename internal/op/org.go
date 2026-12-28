package op

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

// OrgView combines Organization metadata with the caller's role and counts.
type OrgView struct {
	model.Organization
	MyRole      model.OrgRole `json:"my_role"`
	MemberCount int64         `json:"member_count"`
	APIKeyCount int64         `json:"api_key_count"`
	MonthSpent  float64       `json:"month_spent"`
}

// OrgMemberView joins OrgMember with basic user identity fields.
type OrgMemberView struct {
	ID        uint          `json:"id"`
	OrgID     uint          `json:"org_id"`
	UserID    uint          `json:"user_id"`
	Username  string        `json:"username"`
	Email     string        `json:"email"`
	Role      model.OrgRole `json:"role"`
	CreatedAt time.Time     `json:"created_at"`
}

// OrgUpdateInput defines editable organization fields.
type OrgUpdateInput struct {
	Name            *string   `json:"name"`
	Description     *string   `json:"description"`
	MonthlyBudget   *float64  `json:"monthly_budget"`
	SSOEmailDomains *[]string `json:"sso_email_domains"`
	Enabled         *bool     `json:"enabled"`
}

func makeOrgSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' {
			if b.Len() > 0 {
				b.WriteByte('-')
			}
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "org"
	}
	if len(base) > 40 {
		base = base[:40]
	}
	buf := make([]byte, 3)
	_, _ = rand.Read(buf)
	return fmt.Sprintf("%s-%s", base, hex.EncodeToString(buf))
}

func normalizeEmailDomains(domains []string) []string {
	if len(domains) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(domains))
	for _, d := range domains {
		t := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
		if t == "" || !strings.Contains(t, ".") || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// OrgCreate creates a new organization and makes ownerID its initial owner.
func OrgCreate(ctx context.Context, ownerID uint, name, description string, ssoDomains []string) (model.Organization, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return model.Organization{}, errors.New("organization name is required (max 80 chars)")
	}
	org := model.Organization{
		Name:            name,
		Slug:            makeOrgSlug(name),
		Description:     strings.TrimSpace(description),
		OwnerUserID:     ownerID,
		SSOEmailDomains: normalizeEmailDomains(ssoDomains),
		Enabled:         true,
	}
	err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		if err := tx.Create(&org).Error; err != nil {
			return err
		}
		return tx.Create(&model.OrgMember{
			OrgID:  org.ID,
			UserID: ownerID,
			Role:   model.OrgRoleOwner,
		}).Error
	})
	if err != nil {
		return model.Organization{}, err
	}
	return org, nil
}

// OrgGet retrieves an organization by ID.
func OrgGet(ctx context.Context, orgID uint) (model.Organization, error) {
	var org model.Organization
	if err := db.GetDB().WithContext(ctx).First(&org, orgID).Error; err != nil {
		return model.Organization{}, err
	}
	return org, nil
}

// OrgMemberRole returns the user's role in orgID, or ("", false) if not a member.
func OrgMemberRole(ctx context.Context, userID, orgID uint) (model.OrgRole, bool) {
	if orgID == 0 || userID == 0 {
		return "", false
	}
	var member model.OrgMember
	if err := db.GetDB().WithContext(ctx).
		Where("org_id = ? AND user_id = ?", orgID, userID).
		First(&member).Error; err != nil {
		return "", false
	}
	return member.Role, true
}

// OrgCanManageAPIKeys reports whether userID can create/use API keys billed to orgID.
func OrgCanManageAPIKeys(ctx context.Context, userID, orgID uint) bool {
	role, ok := OrgMemberRole(ctx, userID, orgID)
	if !ok {
		return false
	}
	return role == model.OrgRoleOwner || role == model.OrgRoleAdmin || role == model.OrgRoleDeveloper
}

// OrgCanViewBilling reports whether userID can view billing statements/invoices for orgID.
func OrgCanViewBilling(ctx context.Context, userID, orgID uint) bool {
	role, ok := OrgMemberRole(ctx, userID, orgID)
	if !ok {
		return false
	}
	return role == model.OrgRoleOwner || role == model.OrgRoleAdmin || role == model.OrgRoleBilling
}

// OrgCanAdmin reports whether userID is an owner or admin of orgID.
func OrgCanAdmin(ctx context.Context, userID, orgID uint) bool {
	role, ok := OrgMemberRole(ctx, userID, orgID)
	if !ok {
		return false
	}
	return role == model.OrgRoleOwner || role == model.OrgRoleAdmin
}

// OrgListForUser lists organizations visible to userID (all orgs if isAdmin).
func OrgListForUser(ctx context.Context, userID uint, isAdmin bool) ([]OrgView, error) {
	var orgs []model.Organization
	if isAdmin {
		if err := db.GetDB().WithContext(ctx).Order("id DESC").Find(&orgs).Error; err != nil {
			return nil, err
		}
	} else {
		var memberships []model.OrgMember
		if err := db.GetDB().WithContext(ctx).Where("user_id = ?", userID).Find(&memberships).Error; err != nil {
			return nil, err
		}
		if len(memberships) == 0 {
			return []OrgView{}, nil
		}
		ids := make([]uint, 0, len(memberships))
		for _, m := range memberships {
			ids = append(ids, m.OrgID)
		}
		if err := db.GetDB().WithContext(ctx).Where("id IN ?", ids).Order("id DESC").Find(&orgs).Error; err != nil {
			return nil, err
		}
	}

	out := make([]OrgView, 0, len(orgs))
	for _, org := range orgs {
		out = append(out, buildOrgView(ctx, org, userID))
	}
	return out, nil
}

// OrgSummary returns detailed view for a single organization.
func OrgSummary(ctx context.Context, orgID, viewerID uint) (OrgView, error) {
	org, err := OrgGet(ctx, orgID)
	if err != nil {
		return OrgView{}, err
	}
	return buildOrgView(ctx, org, viewerID), nil
}

func buildOrgView(ctx context.Context, org model.Organization, viewerID uint) OrgView {
	role, _ := OrgMemberRole(ctx, viewerID, org.ID)
	var memberCount, keyCount int64
	db.GetDB().WithContext(ctx).Model(&model.OrgMember{}).Where("org_id = ?", org.ID).Count(&memberCount)
	db.GetDB().WithContext(ctx).Model(&model.APIKey{}).Where("org_id = ?", org.ID).Count(&keyCount)

	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	var monthSpent float64
	_ = db.GetDB().WithContext(ctx).Model(&model.BillingRecord{}).
		Where("org_id = ? AND status = ? AND created_at >= ?", org.ID, model.BillingStatusSettled, monthStart).
		Select("COALESCE(SUM(user_cost), 0)").
		Scan(&monthSpent).Error

	return OrgView{
		Organization: org,
		MyRole:       role,
		MemberCount:  memberCount,
		APIKeyCount:  keyCount,
		MonthSpent:   monthSpent,
	}
}

// OrgUpdate updates editable fields on an organization.
func OrgUpdate(ctx context.Context, orgID, actorID uint, isAdmin bool, in OrgUpdateInput) (model.Organization, error) {
	if !isAdmin && !OrgCanAdmin(ctx, actorID, orgID) {
		return model.Organization{}, errors.New("insufficient organization permissions")
	}
	org, err := OrgGet(ctx, orgID)
	if err != nil {
		return model.Organization{}, err
	}
	updates := map[string]any{}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len([]rune(name)) > 80 {
			return model.Organization{}, errors.New("invalid organization name")
		}
		updates["name"] = name
		org.Name = name
	}
	if in.Description != nil {
		desc := strings.TrimSpace(*in.Description)
		updates["description"] = desc
		org.Description = desc
	}
	if in.MonthlyBudget != nil {
		if *in.MonthlyBudget < 0 || math.IsNaN(*in.MonthlyBudget) || math.IsInf(*in.MonthlyBudget, 0) {
			return model.Organization{}, errors.New("monthly_budget must be non-negative")
		}
		updates["monthly_budget"] = *in.MonthlyBudget
		org.MonthlyBudget = *in.MonthlyBudget
	}
	if in.SSOEmailDomains != nil {
		domains := normalizeEmailDomains(*in.SSOEmailDomains)
		updates["sso_email_domains"] = domains
		org.SSOEmailDomains = domains
	}
	if in.Enabled != nil && isAdmin {
		updates["enabled"] = *in.Enabled
		org.Enabled = *in.Enabled
	}
	if len(updates) > 0 {
		if err := db.GetDB().WithContext(ctx).Model(&org).Updates(updates).Error; err != nil {
			return model.Organization{}, err
		}
	}
	return org, nil
}

// OrgListMembers returns all members of orgID with user info.
func OrgListMembers(ctx context.Context, orgID uint) ([]OrgMemberView, error) {
	var members []model.OrgMember
	if err := db.GetDB().WithContext(ctx).Where("org_id = ?", orgID).Order("id ASC").Find(&members).Error; err != nil {
		return nil, err
	}
	out := make([]OrgMemberView, 0, len(members))
	for _, m := range members {
		v := OrgMemberView{
			ID:        m.ID,
			OrgID:     m.OrgID,
			UserID:    m.UserID,
			Role:      m.Role,
			CreatedAt: m.CreatedAt,
		}
		if u, err := UserGetByID(m.UserID); err == nil {
			v.Username = u.Username
			v.Email = u.Email
		}
		out = append(out, v)
	}
	return out, nil
}

func findUserByIdentifier(identifier string) (model.User, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return model.User{}, errors.New("username or email is required")
	}
	if strings.Contains(identifier, "@") {
		return userGetByEmail(identifier)
	}
	id, ok := userNameIndex.Get(identifier)
	if !ok {
		return model.User{}, errors.New("user not found")
	}
	return UserGetByID(uint(id))
}

// OrgAddMember adds an existing user (matched by username or email) to an organization.
func OrgAddMember(ctx context.Context, orgID, actorID uint, isAdmin bool, identifier string, role model.OrgRole) (OrgMemberView, error) {
	if !isAdmin && !OrgCanAdmin(ctx, actorID, orgID) {
		return OrgMemberView{}, errors.New("insufficient organization permissions")
	}
	if role == "" {
		role = model.OrgRoleDeveloper
	}
	if !model.ValidOrgRole(role) {
		return OrgMemberView{}, errors.New("invalid organization role")
	}
	target, err := findUserByIdentifier(identifier)
	if err != nil {
		return OrgMemberView{}, err
	}
	var existing int64
	db.GetDB().WithContext(ctx).Model(&model.OrgMember{}).
		Where("org_id = ? AND user_id = ?", orgID, target.ID).Count(&existing)
	if existing > 0 {
		return OrgMemberView{}, errors.New("user is already a member of this organization")
	}
	m := model.OrgMember{OrgID: orgID, UserID: target.ID, Role: role}
	if err := db.GetDB().WithContext(ctx).Create(&m).Error; err != nil {
		return OrgMemberView{}, err
	}
	return OrgMemberView{
		ID:        m.ID,
		OrgID:     m.OrgID,
		UserID:    m.UserID,
		Username:  target.Username,
		Email:     target.Email,
		Role:      m.Role,
		CreatedAt: m.CreatedAt,
	}, nil
}

// OrgUpdateMemberRole changes a member's role while preventing removal of the last owner.
func OrgUpdateMemberRole(ctx context.Context, orgID, actorID uint, isAdmin bool, targetUserID uint, role model.OrgRole) error {
	if !isAdmin && !OrgCanAdmin(ctx, actorID, orgID) {
		return errors.New("insufficient organization permissions")
	}
	if !model.ValidOrgRole(role) {
		return errors.New("invalid organization role")
	}
	return db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		var member model.OrgMember
		if err := tx.Where("org_id = ? AND user_id = ?", orgID, targetUserID).First(&member).Error; err != nil {
			return errors.New("member not found")
		}
		if member.Role == model.OrgRoleOwner && role != model.OrgRoleOwner {
			var ownerCount int64
			tx.Model(&model.OrgMember{}).Where("org_id = ? AND role = ?", orgID, model.OrgRoleOwner).Count(&ownerCount)
			if ownerCount <= 1 {
				return errors.New("cannot demote the last owner")
			}
		}
		return tx.Model(&member).Update("role", role).Error
	})
}

// OrgRemoveMember removes a member from orgID while protecting the last owner.
func OrgRemoveMember(ctx context.Context, orgID, actorID uint, isAdmin bool, targetUserID uint) error {
	if !isAdmin && !OrgCanAdmin(ctx, actorID, orgID) && actorID != targetUserID {
		return errors.New("insufficient organization permissions")
	}
	return db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		var member model.OrgMember
		if err := tx.Where("org_id = ? AND user_id = ?", orgID, targetUserID).First(&member).Error; err != nil {
			return errors.New("member not found")
		}
		if member.Role == model.OrgRoleOwner {
			var ownerCount int64
			tx.Model(&model.OrgMember{}).Where("org_id = ? AND role = ?", orgID, model.OrgRoleOwner).Count(&ownerCount)
			if ownerCount <= 1 {
				return errors.New("cannot remove the last owner")
			}
		}
		return tx.Delete(&member).Error
	})
}

// OrgTransferFromPersonal atomically moves funds from a member's personal wallet into the organization wallet.
func OrgTransferFromPersonal(ctx context.Context, orgID, userID uint, amount float64) (model.Organization, error) {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 {
		return model.Organization{}, errors.New("transfer amount must be positive")
	}
	if _, ok := OrgMemberRole(ctx, userID, orgID); !ok {
		return model.Organization{}, errors.New("must be an organization member to transfer funds")
	}
	var updatedOrg model.Organization
	err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		debit := tx.Exec(
			"UPDATE users SET balance = balance - ? WHERE id = ? AND balance - frozen >= ?",
			amount, userID, amount,
		)
		if debit.Error != nil {
			return debit.Error
		}
		if debit.RowsAffected != 1 {
			return errInsufficientBalance
		}
		credit := tx.Exec(
			"UPDATE organizations SET balance = balance + ? WHERE id = ?",
			amount, orgID,
		)
		if credit.Error != nil {
			return credit.Error
		}
		if credit.RowsAffected != 1 {
			return errors.New("organization not found")
		}
		if err := ledgerRecord(tx, model.BillingLedger{
			UserID:       userID,
			Kind:         model.LedgerKindAdjust,
			Amount:       -amount,
			BalanceAfter: balanceOf(tx, userID),
			Note:         fmt.Sprintf("转入组织 #%d", orgID),
		}); err != nil {
			return err
		}
		return tx.First(&updatedOrg, orgID).Error
	})
	if err != nil {
		return model.Organization{}, err
	}
	UserTouchBalance(userID)
	return updatedOrg, nil
}

// OrgAdminAdjust lets a system admin adjust an organization's balance delta and/or credit limit.
func OrgAdminAdjust(ctx context.Context, orgID uint, balanceDelta float64, creditLimit *float64) (model.Organization, error) {
	if math.IsNaN(balanceDelta) || math.IsInf(balanceDelta, 0) {
		return model.Organization{}, errors.New("invalid balance_delta")
	}
	if creditLimit != nil && (*creditLimit < 0 || math.IsNaN(*creditLimit) || math.IsInf(*creditLimit, 0)) {
		return model.Organization{}, errors.New("credit_limit must be non-negative")
	}
	var org model.Organization
	err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		if err := tx.First(&org, orgID).Error; err != nil {
			return err
		}
		updates := map[string]any{}
		if balanceDelta != 0 {
			updates["balance"] = gorm.Expr("balance + ?", balanceDelta)
		}
		if creditLimit != nil {
			updates["credit_limit"] = *creditLimit
		}
		if len(updates) > 0 {
			if err := tx.Model(&org).Updates(updates).Error; err != nil {
				return err
			}
		}
		return tx.First(&org, orgID).Error
	})
	return org, err
}

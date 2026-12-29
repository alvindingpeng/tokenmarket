package op

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

// QuotaPackPlanInput defines create/update fields for a quota pack plan.
type QuotaPackPlanInput struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Price         float64  `json:"price"`
	QuotaAmount   float64  `json:"quota_amount"`
	DurationDays  int      `json:"duration_days"`
	DailyLimit    float64  `json:"daily_limit"`
	AllowedModels []string `json:"allowed_models"`
	DiscountRatio float64  `json:"discount_ratio"`
	GrantTier     string   `json:"grant_tier"`
	AutoRenew     bool     `json:"auto_renew"`
	Enabled       bool     `json:"enabled"`
	SortOrder     int      `json:"sort_order"`
}

func normalizeQuotaPackInput(in QuotaPackPlanInput) (QuotaPackPlanInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if in.Name == "" || len(in.Name) > 120 {
		return in, fmt.Errorf("plan name is required")
	}
	if math.IsNaN(in.Price) || math.IsInf(in.Price, 0) || in.Price < 0 {
		return in, fmt.Errorf("price must be non-negative")
	}
	if math.IsNaN(in.QuotaAmount) || math.IsInf(in.QuotaAmount, 0) || in.QuotaAmount <= 0 {
		return in, fmt.Errorf("quota amount must be positive")
	}
	if in.DurationDays <= 0 || in.DurationDays > 3650 {
		return in, fmt.Errorf("duration days must be between 1 and 3650")
	}
	if math.IsNaN(in.DailyLimit) || math.IsInf(in.DailyLimit, 0) || in.DailyLimit < 0 {
		return in, fmt.Errorf("daily limit must be non-negative")
	}
	if in.DiscountRatio == 0 {
		in.DiscountRatio = 1
	}
	if math.IsNaN(in.DiscountRatio) || math.IsInf(in.DiscountRatio, 0) || in.DiscountRatio <= 0 || in.DiscountRatio > 1 {
		return in, fmt.Errorf("discount ratio must be in (0, 1]")
	}
	in.GrantTier = strings.TrimSpace(in.GrantTier)
	if in.GrantTier != "" && !model.IsValidUserTier(model.UserTier(in.GrantTier)) {
		return in, fmt.Errorf("invalid grant_tier")
	}
	cleaned := make([]string, 0, len(in.AllowedModels))
	for _, m := range in.AllowedModels {
		if t := strings.TrimSpace(m); t != "" && !slices.Contains(cleaned, t) {
			cleaned = append(cleaned, t)
		}
	}
	in.AllowedModels = cleaned
	return in, nil
}

// QuotaPackPlanList returns plans sorted by sort_order, optionally filtering enabled-only plans.
func QuotaPackPlanList(ctx context.Context, onlyEnabled bool) ([]model.QuotaPackPlan, error) {
	q := db.GetDB().WithContext(ctx).Order("sort_order ASC, id ASC")
	if onlyEnabled {
		q = q.Where("enabled = ?", true)
	}
	plans := []model.QuotaPackPlan{}
	if err := q.Find(&plans).Error; err != nil {
		return nil, err
	}
	return plans, nil
}

// QuotaPackPlanCreate creates a new quota pack plan.
func QuotaPackPlanCreate(ctx context.Context, in QuotaPackPlanInput) (model.QuotaPackPlan, error) {
	norm, err := normalizeQuotaPackInput(in)
	if err != nil {
		return model.QuotaPackPlan{}, err
	}
	plan := model.QuotaPackPlan{
		Name:          norm.Name,
		Description:   norm.Description,
		Price:         norm.Price,
		QuotaAmount:   norm.QuotaAmount,
		DurationDays:  norm.DurationDays,
		DailyLimit:    norm.DailyLimit,
		AllowedModels: norm.AllowedModels,
		DiscountRatio: norm.DiscountRatio,
		GrantTier:     norm.GrantTier,
		AutoRenew:     norm.AutoRenew,
		Enabled:       norm.Enabled,
		SortOrder:     norm.SortOrder,
	}
	if err := db.GetDB().WithContext(ctx).Create(&plan).Error; err != nil {
		return model.QuotaPackPlan{}, err
	}
	return plan, nil
}

// QuotaPackPlanUpdate updates an existing quota pack plan.
func QuotaPackPlanUpdate(ctx context.Context, id uint, in QuotaPackPlanInput) (model.QuotaPackPlan, error) {
	norm, err := normalizeQuotaPackInput(in)
	if err != nil {
		return model.QuotaPackPlan{}, err
	}
	var plan model.QuotaPackPlan
	if err := db.GetDB().WithContext(ctx).First(&plan, id).Error; err != nil {
		return model.QuotaPackPlan{}, err
	}
	plan.Name = norm.Name
	plan.Description = norm.Description
	plan.Price = norm.Price
	plan.QuotaAmount = norm.QuotaAmount
	plan.DurationDays = norm.DurationDays
	plan.DailyLimit = norm.DailyLimit
	plan.AllowedModels = norm.AllowedModels
	plan.DiscountRatio = norm.DiscountRatio
	plan.GrantTier = norm.GrantTier
	plan.AutoRenew = norm.AutoRenew
	plan.Enabled = norm.Enabled
	plan.SortOrder = norm.SortOrder
	if err := db.GetDB().WithContext(ctx).Save(&plan).Error; err != nil {
		return model.QuotaPackPlan{}, err
	}
	return plan, nil
}

// QuotaPackPlanDelete removes a quota pack plan template (existing user instances remain intact).
func QuotaPackPlanDelete(ctx context.Context, id uint) error {
	res := db.GetDB().WithContext(ctx).Delete(&model.QuotaPackPlan{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// QuotaPackPurchase buys an enabled plan using the user's available wallet balance.
func QuotaPackPurchase(ctx context.Context, userID uint, planID uint) (model.UserQuotaPack, error) {
	var plan model.QuotaPackPlan
	if err := db.GetDB().WithContext(ctx).First(&plan, planID).Error; err != nil {
		return model.UserQuotaPack{}, fmt.Errorf("quota pack plan not found")
	}
	if !plan.Enabled {
		return model.UserQuotaPack{}, fmt.Errorf("quota pack plan is disabled")
	}

	now := time.Now()
	pack := model.UserQuotaPack{
		UserID:        userID,
		PlanID:        plan.ID,
		PlanName:      plan.Name,
		TotalQuota:    plan.QuotaAmount,
		UsedQuota:     0,
		DailyLimit:    plan.DailyLimit,
		DailyUsed:     0,
		DailyResetDay: now.Format("2006-01-02"),
		AllowedModels: slices.Clone(plan.AllowedModels),
		StartsAt:      now,
		ExpiresAt:     now.Add(time.Duration(plan.DurationDays) * 24 * time.Hour),
		Status:        model.QuotaPackStatusActive,
	}

	err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if plan.Price > 0 {
			debit := tx.Exec(
				"UPDATE users SET balance = balance - ? WHERE id = ? AND balance - frozen >= ?",
				plan.Price, userID, plan.Price,
			)
			if debit.Error != nil {
				return debit.Error
			}
			if debit.RowsAffected != 1 {
				return errInsufficientBalance
			}
			if err := ledgerRecord(tx, model.BillingLedger{
				UserID:       userID,
				Kind:         model.LedgerKindPackPurchase,
				Amount:       -plan.Price,
				BalanceAfter: balanceOf(tx, userID),
				Note:         fmt.Sprintf("购买额度包 %s", plan.Name),
			}); err != nil {
				return err
			}
		}
		if plan.GrantTier != "" {
			if err := tx.Model(&model.User{}).Where("id = ?", userID).Update("tier", plan.GrantTier).Error; err != nil {
				return err
			}
		}
		return tx.Create(&pack).Error
	})
	if err != nil {
		return model.UserQuotaPack{}, err
	}
	UserTouchBalance(userID)
	if plan.GrantTier != "" {
		if u, uErr := UserGetByID(userID); uErr == nil {
			u.Tier = model.UserTier(plan.GrantTier)
			userCache.Set(int(userID), u)
		}
	}
	return pack, nil
}

// ActiveSubscriptionDiscount returns the lowest active discount_ratio in (0, 1] across a user's unexpired quota packs.
func ActiveSubscriptionDiscount(ctx context.Context, userID uint) float64 {
	if userID == 0 {
		return 1
	}
	now := time.Now()
	var ratios []float64
	err := db.GetDB().WithContext(ctx).
		Table("user_quota_packs").
		Joins("JOIN quota_pack_plans ON quota_pack_plans.id = user_quota_packs.plan_id").
		Where("user_quota_packs.user_id = ? AND user_quota_packs.status = ? AND user_quota_packs.expires_at > ?", userID, model.QuotaPackStatusActive, now).
		Pluck("quota_pack_plans.discount_ratio", &ratios).Error
	if err != nil || len(ratios) == 0 {
		return 1
	}
	best := 1.0
	for _, r := range ratios {
		if r > 0 && r < best {
			best = r
		}
	}
	return best
}

// QuotaPackGrantAdmin assigns a quota pack plan to a user without charging wallet balance.
func QuotaPackGrantAdmin(ctx context.Context, userID uint, planID uint) (model.UserQuotaPack, error) {
	if _, err := UserGetByID(userID); err != nil {
		return model.UserQuotaPack{}, err
	}
	var plan model.QuotaPackPlan
	if err := db.GetDB().WithContext(ctx).First(&plan, planID).Error; err != nil {
		return model.UserQuotaPack{}, fmt.Errorf("quota pack plan not found")
	}
	now := time.Now()
	pack := model.UserQuotaPack{
		UserID:        userID,
		PlanID:        plan.ID,
		PlanName:      plan.Name,
		TotalQuota:    plan.QuotaAmount,
		UsedQuota:     0,
		DailyLimit:    plan.DailyLimit,
		DailyUsed:     0,
		DailyResetDay: now.Format("2006-01-02"),
		AllowedModels: slices.Clone(plan.AllowedModels),
		StartsAt:      now,
		ExpiresAt:     now.Add(time.Duration(plan.DurationDays) * 24 * time.Hour),
		Status:        model.QuotaPackStatusActive,
	}
	if err := db.GetDB().WithContext(ctx).Create(&pack).Error; err != nil {
		return model.UserQuotaPack{}, err
	}
	return pack, nil
}

// QuotaPackListUser lists a user's quota packs after refreshing expired statuses and daily counters.
func QuotaPackListUser(ctx context.Context, userID uint) ([]model.UserQuotaPack, error) {
	now := time.Now()
	today := now.Format("2006-01-02")
	_ = db.GetDB().WithContext(ctx).Model(&model.UserQuotaPack{}).
		Where("user_id = ? AND status = ? AND expires_at <= ?", userID, model.QuotaPackStatusActive, now).
		Update("status", model.QuotaPackStatusExpired).Error

	packs := []model.UserQuotaPack{}
	if err := db.GetDB().WithContext(ctx).
		Where("user_id = ?", userID).
		Order("CASE WHEN status = 'active' THEN 0 ELSE 1 END, expires_at ASC, id DESC").
		Find(&packs).Error; err != nil {
		return nil, err
	}
	for i := range packs {
		if packs[i].DailyResetDay != today {
			packs[i].DailyUsed = 0
			packs[i].DailyResetDay = today
		}
	}
	return packs, nil
}

func packAllowsModel(pack model.UserQuotaPack, groupModel string) bool {
	if len(pack.AllowedModels) == 0 || groupModel == "" {
		return true
	}
	return slices.Contains(pack.AllowedModels, groupModel)
}

// packReserveTx tries to reserve up to `estimate` from the user's earliest-expiring active quota pack.
func packReserveTx(tx *gorm.DB, userID uint, groupModel string, estimate float64) (uint64, float64, error) {
	if estimate <= 0 {
		return 0, 0, nil
	}
	now := time.Now()
	today := now.Format("2006-01-02")

	var packs []model.UserQuotaPack
	if err := tx.Where("user_id = ? AND status = ? AND expires_at > ?", userID, model.QuotaPackStatusActive, now).
		Order("expires_at ASC, id ASC").
		Find(&packs).Error; err != nil {
		return 0, 0, err
	}

	for _, pack := range packs {
		if !packAllowsModel(pack, groupModel) {
			continue
		}
		dailyUsed := pack.DailyUsed
		if pack.DailyResetDay != today {
			dailyUsed = 0
		}
		remaining := pack.TotalQuota - pack.UsedQuota
		if remaining <= 1e-9 {
			_ = tx.Model(&model.UserQuotaPack{}).Where("id = ?", pack.ID).Update("status", model.QuotaPackStatusExhausted).Error
			continue
		}
		avail := remaining
		if pack.DailyLimit > 0 {
			dailyAvail := pack.DailyLimit - dailyUsed
			if dailyAvail <= 1e-9 {
				continue
			}
			if dailyAvail < avail {
				avail = dailyAvail
			}
		}
		hold := min(estimate, avail)
		if hold <= 1e-9 {
			continue
		}
		nextUsed := pack.UsedQuota + hold
		nextDaily := dailyUsed + hold
		nextStatus := model.QuotaPackStatusActive
		if nextUsed >= pack.TotalQuota-1e-9 {
			nextStatus = model.QuotaPackStatusExhausted
		}
		if err := tx.Model(&model.UserQuotaPack{}).Where("id = ?", pack.ID).Updates(map[string]any{
			"used_quota":      nextUsed,
			"daily_used":      nextDaily,
			"daily_reset_day": today,
			"status":          nextStatus,
		}).Error; err != nil {
			return 0, 0, err
		}
		return pack.ID, hold, nil
	}
	return 0, 0, nil
}

// packSettleTx settles actualUserCost against a reserved quota pack, refunding excess hold or consuming extra remaining quota if available.
func packSettleTx(tx *gorm.DB, packID uint64, packHeld float64, actualUserCost float64) (float64, error) {
	if packID == 0 || packHeld <= 0 {
		return 0, nil
	}
	var pack model.UserQuotaPack
	if err := tx.First(&pack, packID).Error; err != nil {
		return 0, nil
	}

	today := time.Now().Format("2006-01-02")
	dailyUsed := pack.DailyUsed
	if pack.DailyResetDay != today {
		// Day rolled over between reserve and settle; treat today's usage as just the hold if still bounded.
		dailyUsed = packHeld
	}

	// Extra capacity still available on this pack beyond what was already held.
	maxByTotal := packHeld + max(0, pack.TotalQuota-pack.UsedQuota)
	maxAllowed := maxByTotal
	if pack.DailyLimit > 0 {
		maxByDaily := packHeld + max(0, pack.DailyLimit-dailyUsed)
		if maxByDaily < maxAllowed {
			maxAllowed = maxByDaily
		}
	}

	packActual := min(max(0, actualUserCost), maxAllowed)
	delta := packActual - packHeld // negative => refund to pack, positive => consume extra

	nextUsed := max(0, pack.UsedQuota+delta)
	nextDaily := max(0, dailyUsed+delta)
	nextStatus := pack.Status
	if time.Now().After(pack.ExpiresAt) {
		nextStatus = model.QuotaPackStatusExpired
	} else if nextUsed >= pack.TotalQuota-1e-9 {
		nextStatus = model.QuotaPackStatusExhausted
	} else {
		nextStatus = model.QuotaPackStatusActive
	}

	if err := tx.Model(&model.UserQuotaPack{}).Where("id = ?", pack.ID).Updates(map[string]any{
		"used_quota":      nextUsed,
		"daily_used":      nextDaily,
		"daily_reset_day": today,
		"status":          nextStatus,
	}).Error; err != nil {
		return 0, err
	}
	return packActual, nil
}

// packReleaseTx returns a held amount back to the quota pack when a request fails with zero usage.
func packReleaseTx(tx *gorm.DB, packID uint64, packHeld float64) error {
	if packID == 0 || packHeld <= 0 {
		return nil
	}
	var pack model.UserQuotaPack
	if err := tx.First(&pack, packID).Error; err != nil {
		return nil
	}
	today := time.Now().Format("2006-01-02")
	nextUsed := max(0, pack.UsedQuota-packHeld)
	nextDaily := pack.DailyUsed
	if pack.DailyResetDay == today {
		nextDaily = max(0, pack.DailyUsed-packHeld)
	}
	nextStatus := pack.Status
	if time.Now().After(pack.ExpiresAt) {
		nextStatus = model.QuotaPackStatusExpired
	} else if nextUsed < pack.TotalQuota-1e-9 {
		nextStatus = model.QuotaPackStatusActive
	}
	return tx.Model(&model.UserQuotaPack{}).Where("id = ?", pack.ID).Updates(map[string]any{
		"used_quota": nextUsed,
		"daily_used": nextDaily,
		"status":     nextStatus,
	}).Error
}

// QuotaPackToggleAutoRenew allows a user to cancel or re-enable auto-renewal for a quota pack instance.
func QuotaPackToggleAutoRenew(ctx context.Context, userID uint, packID uint64, canceled bool) (model.UserQuotaPack, error) {
	var pack model.UserQuotaPack
	if err := db.GetDB().WithContext(ctx).First(&pack, packID).Error; err != nil {
		return model.UserQuotaPack{}, err
	}
	if pack.UserID != userID {
		return model.UserQuotaPack{}, gorm.ErrRecordNotFound
	}
	if err := db.GetDB().WithContext(ctx).Model(&pack).Update("auto_renew_canceled", canceled).Error; err != nil {
		return model.UserQuotaPack{}, err
	}
	pack.AutoRenewCanceled = canceled
	return pack, nil
}

// QuotaPackProcessAutoRenew expires overdue packs and renews eligible AutoRenew packs inside a write-locked tx.
func QuotaPackProcessAutoRenew(ctx context.Context) (int, error) {
	now := time.Now()
	_ = db.GetDB().WithContext(ctx).Model(&model.UserQuotaPack{}).
		Where("status = ? AND expires_at <= ?", model.QuotaPackStatusActive, now).
		Update("status", model.QuotaPackStatusExpired).Error

	windowStart := now.Add(-24 * time.Hour)
	windowEnd := now.Add(15 * time.Minute)
	var candidates []model.UserQuotaPack
	if err := db.GetDB().WithContext(ctx).
		Where("renewed_at IS NULL AND auto_renew_canceled = ? AND expires_at >= ? AND expires_at <= ?", false, windowStart, windowEnd).
		Limit(200).
		Find(&candidates).Error; err != nil {
		return 0, err
	}
	renewed := 0
	for _, oldPack := range candidates {
		var plan model.QuotaPackPlan
		if err := db.GetDB().WithContext(ctx).First(&plan, oldPack.PlanID).Error; err != nil {
			continue
		}
		if !plan.Enabled || !plan.AutoRenew {
			continue
		}
		var newPack model.UserQuotaPack
		err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := db.AcquireWriteLock(tx); err != nil {
				return err
			}
			claim := tx.Model(&model.UserQuotaPack{}).
				Where("id = ? AND renewed_at IS NULL", oldPack.ID).
				Update("renewed_at", now)
			if claim.Error != nil {
				return claim.Error
			}
			if claim.RowsAffected != 1 {
				return nil
			}
			if plan.Price > 0 {
				debit := tx.Exec(
					"UPDATE users SET balance = balance - ? WHERE id = ? AND balance - frozen >= ?",
					plan.Price, oldPack.UserID, plan.Price,
				)
				if debit.Error != nil {
					return debit.Error
				}
				if debit.RowsAffected != 1 {
					return errInsufficientBalance
				}
				if err := ledgerRecord(tx, model.BillingLedger{
					UserID:       oldPack.UserID,
					Kind:         model.LedgerKindPackPurchase,
					Amount:       -plan.Price,
					BalanceAfter: balanceOf(tx, oldPack.UserID),
					Note:         fmt.Sprintf("自动续订额度包 %s", plan.Name),
				}); err != nil {
					return err
				}
			}
			startAt := oldPack.ExpiresAt
			if startAt.Before(now) {
				startAt = now
			}
			newPack = model.UserQuotaPack{
				UserID:        oldPack.UserID,
				PlanID:        plan.ID,
				PlanName:      plan.Name,
				TotalQuota:    plan.QuotaAmount,
				DailyLimit:    plan.DailyLimit,
				DailyResetDay: startAt.Format("2006-01-02"),
				AllowedModels: slices.Clone(plan.AllowedModels),
				StartsAt:      startAt,
				ExpiresAt:     startAt.Add(time.Duration(plan.DurationDays) * 24 * time.Hour),
				Status:        model.QuotaPackStatusActive,
			}
			return tx.Create(&newPack).Error
		})
		if err != nil {
			continue
		}
		if newPack.ID > 0 {
			renewed++
			if plan.Price > 0 {
				UserTouchBalance(oldPack.UserID)
			}
			if plan.GrantTier != "" {
				if err := db.GetDB().WithContext(ctx).Model(&model.User{}).Where("id = ?", oldPack.UserID).Update("tier", plan.GrantTier).Error; err == nil {
					if u, uErr := UserGetByID(oldPack.UserID); uErr == nil {
						u.Tier = model.UserTier(plan.GrantTier)
						userCache.Set(int(oldPack.UserID), u)
					}
				}
			}
			_ = NotificationCreate(
				ctx,
				oldPack.UserID,
				model.NotificationTypeRecharge,
				"额度包已自动续订",
				fmt.Sprintf("套餐「%s」已自动续订，有效期至 %s。", plan.Name, newPack.ExpiresAt.Format("2006-01-02 15:04")),
				"/wallet",
				newPack.ID,
			)
		}
	}
	return renewed, nil
}

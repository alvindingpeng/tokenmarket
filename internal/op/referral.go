package op

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

// ReferralSummary summarizes a user's invite code and referral earnings.
type ReferralSummary struct {
	Enabled        bool                   `json:"enabled"`
	InviteCode     string                 `json:"invite_code"`
	InvitedCount   int64                  `json:"invited_count"`
	TotalEarned    float64                `json:"total_earned"`
	RegisterBonus  float64                `json:"register_bonus"`
	CommissionRate float64                `json:"commission_rate"`
	CommissionCap  float64                `json:"commission_cap"`
	RecentRewards  []model.ReferralReward `json:"recent_rewards"`
}

// ReferralRewardAdminView adds inviter/invitee usernames for admin listing.
type ReferralRewardAdminView struct {
	model.ReferralReward
	InviterName string `json:"inviter_name"`
	InviteeName string `json:"invitee_name"`
}

// EnsureUserInviteCode lazily assigns a unique 8-character invite code to the user.
func EnsureUserInviteCode(userID uint) (string, error) {
	user, err := UserGetByID(userID)
	if err != nil {
		user, err = loadUser(userID)
		if err != nil {
			return "", err
		}
	}
	if user.InviteCode != nil && strings.TrimSpace(*user.InviteCode) != "" {
		return *user.InviteCode, nil
	}

	for range 8 {
		code, err := randomCode(8)
		if err != nil {
			return "", err
		}
		res := db.GetDB().Model(&model.User{}).
			Where("id = ? AND (invite_code IS NULL OR invite_code = '')", userID).
			Update("invite_code", code)
		if res.Error != nil {
			if strings.Contains(strings.ToLower(res.Error.Error()), "unique") {
				continue
			}
			return "", fmt.Errorf("assign invite code: %w", res.Error)
		}
		if res.RowsAffected == 1 {
			if refreshed, err := loadUser(userID); err == nil {
				userCache.Set(int(userID), refreshed)
			}
			return code, nil
		}
		// Lost race with concurrent assignment: reload and return.
		if refreshed, err := loadUser(userID); err == nil {
			userCache.Set(int(userID), refreshed)
			if refreshed.InviteCode != nil && *refreshed.InviteCode != "" {
				return *refreshed.InviteCode, nil
			}
		}
	}
	return "", fmt.Errorf("failed to allocate unique invite code")
}

func loadUser(id uint) (model.User, error) {
	var u model.User
	if err := db.GetDB().First(&u, id).Error; err != nil {
		return model.User{}, err
	}
	return u, nil
}

// ReferralBindOnRegister links a newly registered user to an inviter by code and grants any configured signup bonus.
func ReferralBindOnRegister(inviteeID uint, inviteCode string) error {
	return ReferralBindOnRegisterWithIP(inviteeID, inviteCode, "")
}

// ReferralBindOnRegisterWithIP links a newly registered user to an inviter and blocks
// self-referral signup bonuses when inviter and invitee share the same registration IP.
func ReferralBindOnRegisterWithIP(inviteeID uint, inviteCode, clientIP string) error {
	code := strings.ToUpper(strings.TrimSpace(inviteCode))
	if code == "" || inviteeID == 0 {
		return nil
	}
	var inviter model.User
	if err := db.GetDB().Where("invite_code = ?", code).First(&inviter).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if inviter.ID == inviteeID {
		return nil
	}

	enabled, _ := SettingGetBool(model.SettingKeyReferralEnabled)
	bonus := SettingGetFloat(model.SettingKeyReferralRegisterBonus)
	blockSameIP, _ := SettingGetBool(model.SettingKeyReferralBlockSameIP)
	ip := strings.TrimSpace(clientIP)
	sameIPBlocked := blockSameIP && ip != "" && inviter.RegisterIP != "" && inviter.RegisterIP == ip
	if sameIPBlocked {
		_ = AuditLogAdd(context.Background(), inviteeID, "referral.self_invite_blocked", fmt.Sprintf("inviter:%d/invitee:%d", inviter.ID, inviteeID), "same register IP: "+ip)
	}
	var creditedInvitee bool

	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.User{}).
			Where("id = ? AND (invited_by IS NULL OR invited_by = 0)", inviteeID).
			Update("invited_by", inviter.ID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return nil
		}
		if !enabled || bonus <= 0 || sameIPBlocked {
			return nil
		}
		sourceKey := fmt.Sprintf("reg:%d", inviteeID)
		var existing int64
		if err := tx.Model(&model.ReferralReward{}).Where("source_key = ?", sourceKey).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return nil
		}
		reward := model.ReferralReward{
			InviterID:    inviter.ID,
			InviteeID:    inviteeID,
			TriggerKind:  model.ReferralTriggerRegister,
			SourceKey:    sourceKey,
			BaseAmount:   bonus,
			Rate:         1,
			RewardAmount: bonus,
			CreatedAt:    time.Now(),
		}
		if err := tx.Create(&reward).Error; err != nil {
			return err
		}
		if err := walletCreditTx(tx, inviteeID, bonus, model.LedgerKindReferral, "受邀注册奖励", inviter.ID, inviter.Username); err != nil {
			return err
		}
		creditedInvitee = true
		return nil
	})
	if err != nil {
		return err
	}
	if refreshed, err := loadUser(inviteeID); err == nil {
		userCache.Set(int(inviteeID), refreshed)
	}
	if creditedInvitee {
		UserTouchBalance(inviteeID)
	}
	return nil
}

// ReferralCreditOnRechargeTx pays an idempotent recharge commission to the invitee's inviter inside the recharge tx.
// Returns the credited inviter user ID (or 0 when no commission was paid) so callers can invalidate cache after commit.
func ReferralCreditOnRechargeTx(tx *gorm.DB, inviteeID uint, orderNo string, credits float64) (uint, error) {
	if inviteeID == 0 || orderNo == "" || credits <= 0 {
		return 0, nil
	}
	enabled, _ := SettingGetBool(model.SettingKeyReferralEnabled)
	if !enabled {
		return 0, nil
	}
	rate := SettingGetFloat(model.SettingKeyReferralCommissionRate)
	if rate <= 0 {
		return 0, nil
	}
	if rate > 1 {
		rate = 1
	}

	var invitee model.User
	if err := tx.Select("id, username, invited_by").First(&invitee, inviteeID).Error; err != nil {
		return 0, nil
	}
	if invitee.InvitedBy == 0 || invitee.InvitedBy == inviteeID {
		return 0, nil
	}

	var inviter model.User
	if err := tx.Select("id, username, status").First(&inviter, invitee.InvitedBy).Error; err != nil {
		return 0, nil
	}
	if inviter.Status != model.StatusActive {
		return 0, nil
	}

	rewardAmount := credits * rate
	if capVal := SettingGetFloat(model.SettingKeyReferralCommissionCap); capVal > 0 && rewardAmount > capVal {
		rewardAmount = capVal
	}
	if rewardAmount <= 0 {
		return 0, nil
	}

	sourceKey := "chg:" + orderNo
	var existing int64
	if err := tx.Model(&model.ReferralReward{}).Where("source_key = ?", sourceKey).Count(&existing).Error; err != nil {
		return 0, err
	}
	if existing > 0 {
		return 0, nil
	}

	row := model.ReferralReward{
		InviterID:    inviter.ID,
		InviteeID:    inviteeID,
		TriggerKind:  model.ReferralTriggerRecharge,
		SourceKey:    sourceKey,
		BaseAmount:   credits,
		Rate:         rate,
		RewardAmount: rewardAmount,
		CreatedAt:    time.Now(),
	}
	if err := tx.Create(&row).Error; err != nil {
		return 0, err
	}
	if err := walletCreditTx(tx, inviter.ID, rewardAmount, model.LedgerKindReferral, "邀请充值返佣 "+orderNo, inviteeID, invitee.Username); err != nil {
		return 0, err
	}
	return inviter.ID, nil
}

// ReferralSummaryForUser returns the caller's referral stats and recent reward rows.
func ReferralSummaryForUser(ctx context.Context, userID uint) (ReferralSummary, error) {
	code, err := EnsureUserInviteCode(userID)
	if err != nil {
		return ReferralSummary{}, err
	}
	enabled, _ := SettingGetBool(model.SettingKeyReferralEnabled)
	bonus := SettingGetFloat(model.SettingKeyReferralRegisterBonus)
	rate := SettingGetFloat(model.SettingKeyReferralCommissionRate)
	capVal := SettingGetFloat(model.SettingKeyReferralCommissionCap)

	var invitedCount int64
	if err := db.GetDB().WithContext(ctx).Model(&model.User{}).Where("invited_by = ?", userID).Count(&invitedCount).Error; err != nil {
		return ReferralSummary{}, err
	}

	var totalEarned float64
	if err := db.GetDB().WithContext(ctx).Model(&model.ReferralReward{}).
		Where("inviter_id = ? AND trigger_kind = ?", userID, model.ReferralTriggerRecharge).
		Select("COALESCE(SUM(reward_amount), 0)").
		Scan(&totalEarned).Error; err != nil {
		return ReferralSummary{}, err
	}

	rewards := []model.ReferralReward{}
	if err := db.GetDB().WithContext(ctx).
		Where("inviter_id = ? OR invitee_id = ?", userID, userID).
		Order("id DESC").
		Limit(20).
		Find(&rewards).Error; err != nil {
		return ReferralSummary{}, err
	}

	return ReferralSummary{
		Enabled:        enabled,
		InviteCode:     code,
		InvitedCount:   invitedCount,
		TotalEarned:    totalEarned,
		RegisterBonus:  bonus,
		CommissionRate: rate,
		CommissionCap:  capVal,
		RecentRewards:  rewards,
	}, nil
}

// ReferralRewardsListAdmin returns paginated referral payout records for admins.
func ReferralRewardsListAdmin(ctx context.Context, limit, offset int) ([]ReferralRewardAdminView, int64, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int64
	if err := db.GetDB().WithContext(ctx).Model(&model.ReferralReward{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.ReferralReward
	if err := db.GetDB().WithContext(ctx).Order("id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]ReferralRewardAdminView, 0, len(rows))
	for _, r := range rows {
		var inviterName, inviteeName string
		if u, err := UserGetByID(r.InviterID); err == nil {
			inviterName = u.Username
		}
		if u, err := UserGetByID(r.InviteeID); err == nil {
			inviteeName = u.Username
		}
		out = append(out, ReferralRewardAdminView{
			ReferralReward: r,
			InviterName:    inviterName,
			InviteeName:    inviteeName,
		})
	}
	return out, total, nil
}

package op

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

// MonthlyStatementLine aggregates usage and spend for one model in a billing month.
type MonthlyStatementLine struct {
	Model           string  `json:"model"`
	Requests        int64   `json:"requests"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	Cost            float64 `json:"cost"`
}

// MonthlyStatement represents a printable electronic statement / invoice for a user or organization.
type MonthlyStatement struct {
	InvoiceID    string                 `json:"invoice_id"`
	Month        string                 `json:"month"`
	AccountType  string                 `json:"account_type"` // personal | organization
	AccountName    string                 `json:"account_name"`
	AccountEmail   string                 `json:"account_email,omitempty"`
	InvoiceTitle   string                 `json:"invoice_title,omitempty"`
	InvoiceTaxID   string                 `json:"invoice_tax_id,omitempty"`
	InvoiceAddress string                 `json:"invoice_address,omitempty"`
	BillingEmail   string                 `json:"billing_email,omitempty"`
	UserID         uint                   `json:"user_id,omitempty"`
	OrgID        uint                   `json:"org_id,omitempty"`
	Currency     string                 `json:"currency"`
	PeriodStart  string                 `json:"period_start"`
	PeriodEnd    string                 `json:"period_end"`
	TotalSpent   float64                `json:"total_spent"`
	TotalRech    float64                `json:"total_recharged"`
	Balance      float64                `json:"balance"`
	CreditLimit  float64                `json:"credit_limit"`
	TotalReqs    int64                  `json:"total_requests"`
	Lines        []MonthlyStatementLine `json:"lines"`
	GeneratedAt  string                 `json:"generated_at"`
}

// BuildMonthlyStatement builds a monthly electronic statement for a personal account (orgID==0) or organization (orgID>0).
func BuildMonthlyStatement(ctx context.Context, userID, orgID uint, month string) (MonthlyStatement, error) {
	month = strings.TrimSpace(month)
	if month == "" {
		month = time.Now().Format("2006-01")
	}
	parsed, err := time.ParseInLocation("2006-01", month, time.Local)
	if err != nil {
		return MonthlyStatement{}, fmt.Errorf("invalid month format, want YYYY-MM")
	}
	start := time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 1, 0)
	compact := start.Format("200601")

	stmt := MonthlyStatement{
		Month:       month,
		Currency:    model.LedgerCurrency,
		PeriodStart: start.Format("2006-01-02"),
		PeriodEnd:   end.AddDate(0, 0, -1).Format("2006-01-02"),
		GeneratedAt: time.Now().Format(time.RFC3339),
		Lines:       []MonthlyStatementLine{},
	}

	query := db.GetDB().WithContext(ctx).Model(&model.BillingRecord{}).
		Where("status = ? AND created_at >= ? AND created_at < ?", model.BillingStatusSettled, start, end)

	if orgID > 0 {
		org, err := OrgGet(ctx, orgID)
		if err != nil {
			return MonthlyStatement{}, err
		}
		stmt.InvoiceID = fmt.Sprintf("INV-%s-O%d", compact, orgID)
		stmt.AccountType = "organization"
		stmt.AccountName = org.Name
		stmt.InvoiceTitle = org.InvoiceTitle
		stmt.InvoiceTaxID = org.InvoiceTaxID
		stmt.InvoiceAddress = org.InvoiceAddress
		stmt.BillingEmail = org.BillingEmail
		stmt.OrgID = org.ID
		stmt.Balance = org.Balance
		stmt.CreditLimit = org.CreditLimit
		query = query.Where("org_id = ?", orgID)
	} else {
		user, err := UserGetByID(userID)
		if err != nil {
			return MonthlyStatement{}, err
		}
		stmt.InvoiceID = fmt.Sprintf("INV-%s-U%d", compact, userID)
		stmt.AccountType = "personal"
		stmt.AccountName = user.Username
		stmt.AccountEmail = user.Email
		stmt.InvoiceTitle = user.InvoiceTitle
		stmt.InvoiceTaxID = user.InvoiceTaxID
		stmt.InvoiceAddress = user.InvoiceAddress
		stmt.BillingEmail = user.BillingEmail
		stmt.UserID = user.ID
		stmt.Balance = user.Balance
		stmt.CreditLimit = user.CreditLimit
		query = query.Where("user_id = ? AND org_id = 0", userID)

		var rech float64
		_ = db.GetDB().WithContext(ctx).Model(&model.RechargeOrder{}).
			Where("user_id = ? AND status = ? AND created_at >= ? AND created_at < ?", userID, model.RechargeStatusPaid, start, end).
			Select("COALESCE(SUM(credits + bonus), 0)").
			Scan(&rech).Error
		stmt.TotalRech = rech
	}

	type aggRow struct {
		ModelName       string
		Requests        int64
		InputTokens     int64
		OutputTokens    int64
		CacheReadTokens int64
		Cost            float64
	}
	var rows []aggRow
	if err := query.
		Select("group_model AS model_name, COUNT(*) AS requests, COALESCE(SUM(input_token),0) AS input_tokens, COALESCE(SUM(output_token),0) AS output_tokens, COALESCE(SUM(cache_read_token),0) AS cache_read_tokens, COALESCE(SUM(user_cost),0) AS cost").
		Group("group_model").
		Scan(&rows).Error; err != nil {
		return MonthlyStatement{}, err
	}

	for _, r := range rows {
		mName := r.ModelName
		if mName == "" {
			mName = "unknown"
		}
		stmt.Lines = append(stmt.Lines, MonthlyStatementLine{
			Model:           mName,
			Requests:        r.Requests,
			InputTokens:     r.InputTokens,
			OutputTokens:    r.OutputTokens,
			CacheReadTokens: r.CacheReadTokens,
			Cost:            r.Cost,
		})
		stmt.TotalReqs += r.Requests
		stmt.TotalSpent += r.Cost
	}
	sort.Slice(stmt.Lines, func(i, j int) bool {
		return stmt.Lines[i].Cost > stmt.Lines[j].Cost
	})
	return stmt, nil
}

// UserUpdateBillingProfile updates personal invoice title, tax ID, address, and billing email.
func UserUpdateBillingProfile(ctx context.Context, userID uint, title, taxID, address, billingEmail string) error {
	if err := db.GetDB().WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{
		"invoice_title":   title,
		"invoice_tax_id":  taxID,
		"invoice_address": address,
		"billing_email":   billingEmail,
	}).Error; err != nil {
		return err
	}
	if u, uErr := UserGetByID(userID); uErr == nil {
		u.InvoiceTitle = title
		u.InvoiceTaxID = taxID
		u.InvoiceAddress = address
		u.BillingEmail = billingEmail
		userCache.Set(int(userID), u)
	}
	return nil
}

// OrgUpdateBillingProfile updates organization invoice title, tax ID, address, and billing email.
func OrgUpdateBillingProfile(ctx context.Context, orgID uint, title, taxID, address, billingEmail string) error {
	return db.GetDB().WithContext(ctx).Model(&model.Organization{}).Where("id = ?", orgID).Updates(map[string]any{
		"invoice_title":   title,
		"invoice_tax_id":  taxID,
		"invoice_address": address,
		"billing_email":   billingEmail,
	}).Error
}

package handlers

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/billing").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/auto-recharge", http.MethodGet).
				Handle(getAutoRecharge),
		).
		AddRoute(
			router.NewRoute("/auto-recharge", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(updateAutoRecharge),
		).
		AddRoute(
			router.NewRoute("/invoice", http.MethodGet).
				Handle(getMonthlyInvoice),
		).
		AddRoute(
			router.NewRoute("/profile", http.MethodGet).
				Handle(getBillingProfile),
		).
		AddRoute(
			router.NewRoute("/profile", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(updateBillingProfile),
		)
}

func getBillingProfile(c *gin.Context) {
	callerID, role := middleware.CurrentUser(c)
	if rawOrg := strings.TrimSpace(c.Query("org_id")); rawOrg != "" && rawOrg != "0" {
		orgID, err := strconv.ParseUint(rawOrg, 10, 64)
		if err != nil || orgID == 0 {
			resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
			return
		}
		if role != model.RoleAdmin && !op.OrgCanViewBilling(c.Request.Context(), callerID, uint(orgID)) {
			resp.Error(c, http.StatusForbidden, "insufficient organization billing permissions")
			return
		}
		org, err := op.OrgGet(c.Request.Context(), uint(orgID))
		if err != nil {
			resp.Error(c, http.StatusNotFound, err.Error())
			return
		}
		resp.Success(c, gin.H{
			"org_id":          org.ID,
			"invoice_title":   org.InvoiceTitle,
			"invoice_tax_id":  org.InvoiceTaxID,
			"invoice_address": org.InvoiceAddress,
			"billing_email":   org.BillingEmail,
		})
		return
	}
	u, err := op.UserGetByID(callerID)
	if err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"org_id":          0,
		"invoice_title":   u.InvoiceTitle,
		"invoice_tax_id":  u.InvoiceTaxID,
		"invoice_address": u.InvoiceAddress,
		"billing_email":   u.BillingEmail,
	})
}

func updateBillingProfile(c *gin.Context) {
	callerID, role := middleware.CurrentUser(c)
	var req struct {
		OrgID          uint   `json:"org_id"`
		InvoiceTitle   string `json:"invoice_title"`
		InvoiceTaxID   string `json:"invoice_tax_id"`
		InvoiceAddress string `json:"invoice_address"`
		BillingEmail   string `json:"billing_email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	req.InvoiceTitle = strings.TrimSpace(req.InvoiceTitle)
	req.InvoiceTaxID = strings.TrimSpace(req.InvoiceTaxID)
	req.InvoiceAddress = strings.TrimSpace(req.InvoiceAddress)
	req.BillingEmail = strings.TrimSpace(req.BillingEmail)
	if req.BillingEmail != "" && !model.ValidEmail(req.BillingEmail) {
		resp.Error(c, http.StatusBadRequest, "invalid billing_email")
		return
	}
	if req.OrgID > 0 {
		if role != model.RoleAdmin && !op.OrgCanAdmin(c.Request.Context(), callerID, req.OrgID) {
			resp.Error(c, http.StatusForbidden, "only organization owners or admins can update billing profile")
			return
		}
		if err := op.OrgUpdateBillingProfile(c.Request.Context(), req.OrgID, req.InvoiceTitle, req.InvoiceTaxID, req.InvoiceAddress, req.BillingEmail); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		if err := op.UserUpdateBillingProfile(c.Request.Context(), callerID, req.InvoiceTitle, req.InvoiceTaxID, req.InvoiceAddress, req.BillingEmail); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	resp.Success(c, req)
}

func getAutoRecharge(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	u, err := op.UserGetByID(userID)
	if err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"enabled":      u.AutoRechargeEnabled,
		"threshold":    u.AutoRechargeThreshold,
		"amount":       u.AutoRechargeAmount,
		"credit_limit": u.CreditLimit,
		"last_at":      u.AutoRechargeLastAt,
	})
}

func updateAutoRecharge(c *gin.Context) {
	var req struct {
		Enabled   bool    `json:"enabled"`
		Threshold float64 `json:"threshold"`
		Amount    float64 `json:"amount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	if err := op.UserUpdateAutoRecharge(userID, req.Enabled, req.Threshold, req.Amount); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"enabled":   req.Enabled,
		"threshold": req.Threshold,
		"amount":    req.Amount,
	})
}

func getMonthlyInvoice(c *gin.Context) {
	callerID, role := middleware.CurrentUser(c)
	targetUserID := callerID
	var orgID uint

	if rawOrg := strings.TrimSpace(c.Query("org_id")); rawOrg != "" && rawOrg != "0" {
		parsed, err := strconv.ParseUint(rawOrg, 10, 64)
		if err != nil || parsed == 0 {
			resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
			return
		}
		orgID = uint(parsed)
		if role != model.RoleAdmin && !op.OrgCanViewBilling(c.Request.Context(), callerID, orgID) {
			resp.Error(c, http.StatusForbidden, "insufficient organization billing permissions")
			return
		}
	} else if rawUser := strings.TrimSpace(c.Query("user_id")); rawUser != "" && role == model.RoleAdmin {
		if parsed, err := strconv.ParseUint(rawUser, 10, 64); err == nil && parsed > 0 {
			targetUserID = uint(parsed)
		}
	}

	month := strings.TrimSpace(c.Query("month"))
	stmt, err := op.BuildMonthlyStatement(c.Request.Context(), targetUserID, orgID, month)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}

	format := strings.ToLower(strings.TrimSpace(c.Query("format")))
	switch format {
	case "csv":
		var buf bytes.Buffer
		buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
		w := csv.NewWriter(&buf)
		_ = w.Write([]string{"Invoice ID", "Month", "Account", "Invoice Title", "Tax ID", "Billing Email", "Model", "Requests", "Input Tokens", "Output Tokens", "Cache Read Tokens", "Cost (" + stmt.Currency + ")"})
		for _, line := range stmt.Lines {
			_ = w.Write([]string{
				sanitizeCSVCell(stmt.InvoiceID),
				sanitizeCSVCell(stmt.Month),
				sanitizeCSVCell(stmt.AccountName),
				sanitizeCSVCell(stmt.InvoiceTitle),
				sanitizeCSVCell(stmt.InvoiceTaxID),
				sanitizeCSVCell(stmt.BillingEmail),
				sanitizeCSVCell(line.Model),
				strconv.FormatInt(line.Requests, 10),
				strconv.FormatInt(line.InputTokens, 10),
				strconv.FormatInt(line.OutputTokens, 10),
				strconv.FormatInt(line.CacheReadTokens, 10),
				fmt.Sprintf("%.6f", line.Cost),
			})
		}
		_ = w.Write([]string{"TOTAL", stmt.Month, stmt.AccountName, stmt.InvoiceTitle, stmt.InvoiceTaxID, stmt.BillingEmail, "", strconv.FormatInt(stmt.TotalReqs, 10), "", "", "", fmt.Sprintf("%.6f", stmt.TotalSpent)})
		w.Flush()
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, stmt.InvoiceID))
		c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
	case "html":
		siteName, _ := op.SettingGetString(model.SettingKeySiteName)
		if strings.TrimSpace(siteName) == "" {
			siteName = "Switchyard"
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(renderInvoiceHTML(siteName, stmt)))
	default:
		resp.Success(c, stmt)
	}
}

func renderInvoiceHTML(siteName string, stmt op.MonthlyStatement) string {
	var rows strings.Builder
	for _, l := range stmt.Lines {
		fmt.Fprintf(&rows,
			"<tr><td>%s</td><td class=\"num\">%d</td><td class=\"num\">%d</td><td class=\"num\">%d</td><td class=\"num\">%.6f %s</td></tr>\n",
			html.EscapeString(l.Model), l.Requests, l.InputTokens, l.OutputTokens, l.Cost, html.EscapeString(stmt.Currency),
		)
	}
	if len(stmt.Lines) == 0 {
		rows.WriteString(`<tr><td colspan="5" style="text-align:center;color:#64748b;padding:24px;">No usage records for this billing period.</td></tr>`)
	}
	var billToHTML string
	if stmt.InvoiceTitle != "" || stmt.InvoiceTaxID != "" || stmt.InvoiceAddress != "" || stmt.BillingEmail != "" {
		billToHTML = fmt.Sprintf(
			`<div style="margin-bottom:20px;padding:12px 14px;background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;font-size:12px;">
  <div style="font-weight:600;margin-bottom:4px;">Bill To / 开票信息</div>
  %s%s%s%s
</div>`,
			optionalInvoiceLine("Title / 抬头", stmt.InvoiceTitle),
			optionalInvoiceLine("Tax ID / 税号", stmt.InvoiceTaxID),
			optionalInvoiceLine("Address / 地址", stmt.InvoiceAddress),
			optionalInvoiceLine("Billing Email / 邮箱", stmt.BillingEmail),
		)
	}
	return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>%s - %s</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; color: #0f172a; background: #f8fafc; margin: 0; padding: 32px 16px; }
  .sheet { max-width: 820px; margin: 0 auto; background: #fff; border: 1px solid #e2e8f0; border-radius: 12px; padding: 36px; box-shadow: 0 4px 16px rgba(15,23,42,.05); }
  .header { display: flex; justify-content: space-between; align-items: flex-start; border-bottom: 1px solid #e2e8f0; padding-bottom: 20px; margin-bottom: 24px; }
  h1 { margin: 0 0 6px; font-size: 22px; }
  .muted { color: #64748b; font-size: 13px; }
  .summary { display: grid; grid-template-columns: repeat(4, 1fr); gap: 12px; margin-bottom: 24px; }
  .card { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 12px; }
  .card .label { font-size: 12px; color: #64748b; margin-bottom: 4px; }
  .card .val { font-size: 16px; font-weight: 600; }
  table { width: 100%%; border-collapse: collapse; font-size: 13px; }
  th, td { border-bottom: 1px solid #e2e8f0; padding: 10px 8px; text-align: left; }
  th { background: #f8fafc; font-weight: 600; color: #475569; }
  .num { text-align: right; font-variant-numeric: tabular-nums; }
  .total td { font-weight: 700; border-top: 2px solid #0f172a; border-bottom: none; padding-top: 12px; }
  .actions { text-align: right; margin-bottom: 16px; }
  .btn { background: #0f172a; color: #fff; border: none; border-radius: 8px; padding: 8px 16px; font-size: 13px; cursor: pointer; }
  @media print { body { background: #fff; padding: 0; } .sheet { border: none; box-shadow: none; padding: 0; } .actions { display: none; } }
</style>
</head>
<body>
  <div class="sheet">
    <div class="actions"><button class="btn" onclick="window.print()">Print / Save PDF</button></div>
    <div class="header">
      <div>
        <h1>%s</h1>
        <div class="muted">Monthly Electronic Statement / Invoice</div>
      </div>
      <div style="text-align:right">
        <div style="font-weight:700">%s</div>
        <div class="muted">Period: %s ~ %s</div>
        <div class="muted">Account: %s (%s)</div>
      </div>
    </div>
    <div class="summary">
      <div class="card"><div class="label">Total Spend</div><div class="val">%.4f %s</div></div>
      <div class="card"><div class="label">Total Requests</div><div class="val">%d</div></div>
      <div class="card"><div class="label">Current Balance</div><div class="val">%.4f %s</div></div>
      <div class="card"><div class="label">Credit Limit</div><div class="val">%.4f %s</div></div>
    </div>
    %s
    <table>
      <thead>
        <tr><th>Model</th><th class="num">Requests</th><th class="num">Input Tokens</th><th class="num">Output Tokens</th><th class="num">Cost</th></tr>
      </thead>
      <tbody>
        %s
        <tr class="total">
          <td>Total</td>
          <td class="num">%d</td>
          <td class="num">-</td>
          <td class="num">-</td>
          <td class="num">%.6f %s</td>
        </tr>
      </tbody>
    </table>
    <div class="muted" style="margin-top:24px;">Generated at %s</div>
  </div>
</body>
</html>`,
		html.EscapeString(stmt.InvoiceID),
		html.EscapeString(siteName),
		html.EscapeString(siteName),
		html.EscapeString(stmt.InvoiceID),
		html.EscapeString(stmt.PeriodStart),
		html.EscapeString(stmt.PeriodEnd),
		html.EscapeString(stmt.AccountName),
		html.EscapeString(stmt.AccountType),
		stmt.TotalSpent, html.EscapeString(stmt.Currency),
		stmt.TotalReqs,
		stmt.Balance, html.EscapeString(stmt.Currency),
		stmt.CreditLimit, html.EscapeString(stmt.Currency),
		billToHTML,
		rows.String(),
		stmt.TotalReqs,
		stmt.TotalSpent, html.EscapeString(stmt.Currency),
		html.EscapeString(stmt.GeneratedAt),
	)
}

func optionalInvoiceLine(label, val string) string {
	val = strings.TrimSpace(val)
	if val == "" {
		return ""
	}
	return fmt.Sprintf(`<div class="muted">%s: <span style="color:#0f172a;">%s</span></div>`, html.EscapeString(label), html.EscapeString(val))
}

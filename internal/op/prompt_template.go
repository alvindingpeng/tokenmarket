package op

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

var (
	promptVarPattern  = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)
	promptSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,95}$`)
)

// PromptTemplateInput holds fields for creating or updating a prompt template.
type PromptTemplateInput struct {
	OrgID        uint     `json:"org_id"`
	Slug         string   `json:"slug"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	SystemPrompt string   `json:"system_prompt"`
	UserTemplate string   `json:"user_template"`
	DefaultModel string   `json:"default_model"`
	Temperature  *float64 `json:"temperature"`
	MaxTokens    int      `json:"max_tokens"`
	Enabled      *bool    `json:"enabled"`
}

// ExtractPromptVariables returns sorted unique placeholder variable names found in templates.
func ExtractPromptVariables(texts ...string) []string {
	var out []string
	for _, txt := range texts {
		for _, m := range promptVarPattern.FindAllStringSubmatch(txt, -1) {
			if len(m) >= 2 && !slices.Contains(out, m[1]) {
				out = append(out, m[1])
			}
		}
	}
	slices.Sort(out)
	return out
}

// RenderPromptString substitutes `{{var}}` placeholders using vars map.
func RenderPromptString(tpl string, vars map[string]string) string {
	if tpl == "" || len(vars) == 0 {
		return tpl
	}
	return promptVarPattern.ReplaceAllStringFunc(tpl, func(token string) string {
		m := promptVarPattern.FindStringSubmatch(token)
		if len(m) < 2 {
			return token
		}
		if val, ok := vars[m[1]]; ok {
			return val
		}
		return token
	})
}

func normalizePromptSlug(raw string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if !promptSlugPattern.MatchString(slug) {
		return "", fmt.Errorf("slug must be 2-96 lowercase letters, digits, hyphens, or underscores")
	}
	return slug, nil
}

// PromptTemplateList lists templates owned by userID (or belonging to orgs where userID is a member).
func PromptTemplateList(ctx context.Context, userID uint, orgID uint) ([]model.PromptTemplate, error) {
	q := db.GetDB().WithContext(ctx).Model(&model.PromptTemplate{}).Order("updated_at DESC, id DESC")
	if orgID > 0 {
		if _, ok := OrgMemberRole(ctx, userID, orgID); !ok {
			return nil, fmt.Errorf("not a member of this organization")
		}
		q = q.Where("org_id = ?", orgID)
	} else {
		q = q.Where("user_id = ?", userID)
	}
	items := []model.PromptTemplate{}
	if err := q.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// PromptTemplateCreate creates a new version-1 PromptTemplate.
func PromptTemplateCreate(ctx context.Context, userID uint, in PromptTemplateInput) (model.PromptTemplate, error) {
	slug, err := normalizePromptSlug(in.Slug)
	if err != nil {
		return model.PromptTemplate{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return model.PromptTemplate{}, fmt.Errorf("name is required")
	}
	if in.OrgID > 0 && !OrgCanManageAPIKeys(ctx, userID, in.OrgID) {
		return model.PromptTemplate{}, fmt.Errorf("insufficient organization permissions")
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.MaxTokens < 0 {
		in.MaxTokens = 0
	}
	tpl := model.PromptTemplate{
		UserID:       userID,
		OrgID:        in.OrgID,
		Slug:         slug,
		Name:         name,
		Description:  strings.TrimSpace(in.Description),
		Version:      1,
		SystemPrompt: in.SystemPrompt,
		UserTemplate: in.UserTemplate,
		DefaultModel: strings.TrimSpace(in.DefaultModel),
		Temperature:  in.Temperature,
		MaxTokens:    in.MaxTokens,
		Variables:    ExtractPromptVariables(in.SystemPrompt, in.UserTemplate),
		Enabled:      enabled,
	}
	if err := db.GetDB().WithContext(ctx).Create(&tpl).Error; err != nil {
		return model.PromptTemplate{}, err
	}
	return tpl, nil
}

// PromptTemplateUpdate updates a PromptTemplate and bumps Version when prompt content or default model changes.
func PromptTemplateUpdate(ctx context.Context, userID uint, id uint, in PromptTemplateInput) (model.PromptTemplate, error) {
	var tpl model.PromptTemplate
	if err := db.GetDB().WithContext(ctx).First(&tpl, id).Error; err != nil {
		return model.PromptTemplate{}, err
	}
	if tpl.UserID != userID && (tpl.OrgID == 0 || !OrgCanManageAPIKeys(ctx, userID, tpl.OrgID)) {
		return model.PromptTemplate{}, gorm.ErrRecordNotFound
	}
	if strings.TrimSpace(in.Slug) != "" {
		slug, err := normalizePromptSlug(in.Slug)
		if err != nil {
			return model.PromptTemplate{}, err
		}
		tpl.Slug = slug
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		tpl.Name = name
	}
	tpl.Description = strings.TrimSpace(in.Description)
	defaultModel := strings.TrimSpace(in.DefaultModel)
	if tpl.SystemPrompt != in.SystemPrompt || tpl.UserTemplate != in.UserTemplate || tpl.DefaultModel != defaultModel {
		tpl.Version++
	}
	tpl.SystemPrompt = in.SystemPrompt
	tpl.UserTemplate = in.UserTemplate
	tpl.DefaultModel = defaultModel
	tpl.Temperature = in.Temperature
	if in.MaxTokens >= 0 {
		tpl.MaxTokens = in.MaxTokens
	}
	tpl.Variables = ExtractPromptVariables(tpl.SystemPrompt, tpl.UserTemplate)
	if in.Enabled != nil {
		tpl.Enabled = *in.Enabled
	}
	if err := db.GetDB().WithContext(ctx).Save(&tpl).Error; err != nil {
		return model.PromptTemplate{}, err
	}
	return tpl, nil
}

// PromptTemplateDelete deletes a PromptTemplate owned by userID (or manageable org).
func PromptTemplateDelete(ctx context.Context, userID uint, id uint) error {
	var tpl model.PromptTemplate
	if err := db.GetDB().WithContext(ctx).First(&tpl, id).Error; err != nil {
		return err
	}
	if tpl.UserID != userID && (tpl.OrgID == 0 || !OrgCanManageAPIKeys(ctx, userID, tpl.OrgID)) {
		return gorm.ErrRecordNotFound
	}
	return db.GetDB().WithContext(ctx).Delete(&tpl).Error
}

// PromptTemplateResolve looks up an enabled template by slug or numeric ID for the caller's user/org scope.
func PromptTemplateResolve(ctx context.Context, userID, orgID uint, ref string) (model.PromptTemplate, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return model.PromptTemplate{}, fmt.Errorf("prompt_id is empty")
	}
	var tpl model.PromptTemplate
	q := db.GetDB().WithContext(ctx).Where("enabled = ?", true)
	if orgID > 0 {
		q = q.Where("(org_id = ? OR user_id = ?)", orgID, userID)
	} else {
		q = q.Where("user_id = ?", userID)
	}
	if numID, err := strconv.ParseUint(ref, 10, 64); err == nil && numID > 0 {
		if err := q.Where("id = ? OR slug = ?", numID, strings.ToLower(ref)).First(&tpl).Error; err != nil {
			return model.PromptTemplate{}, fmt.Errorf("prompt template %q not found", ref)
		}
		return tpl, nil
	}
	if err := q.Where("slug = ?", strings.ToLower(ref)).First(&tpl).Error; err != nil {
		return model.PromptTemplate{}, fmt.Errorf("prompt template %q not found", ref)
	}
	return tpl, nil
}

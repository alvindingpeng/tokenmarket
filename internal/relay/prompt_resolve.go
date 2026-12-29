package relay

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ApplyPromptTemplate resolves `prompt_id` + optional `prompt_variables` (or `variables`)
// from a JSON relay request body, merges template system/user prompts and defaults,
// strips the Switchyard-only keys before forwarding upstream, and sets `X-Switchyard-Prompt`.
func ApplyPromptTemplate(c *gin.Context, rawBody []byte, protocol model.Protocol) ([]byte, error) {
	promptRef := strings.TrimSpace(gjson.GetBytes(rawBody, "prompt_id").String())
	if promptRef == "" {
		return rawBody, nil
	}
	userID := uint(c.GetInt("api_key_user_id"))
	orgID := uint(c.GetInt("api_key_org_id"))
	tpl, err := op.PromptTemplateResolve(c.Request.Context(), userID, orgID, promptRef)
	if err != nil {
		return rawBody, err
	}

	vars := make(map[string]string)
	varNode := gjson.GetBytes(rawBody, "prompt_variables")
	if !varNode.Exists() {
		varNode = gjson.GetBytes(rawBody, "variables")
	}
	if varNode.IsObject() {
		varNode.ForEach(func(k, v gjson.Result) bool {
			vars[k.String()] = v.String()
			return true
		})
	}

	renderedSystem := op.RenderPromptString(tpl.SystemPrompt, vars)
	renderedUser := op.RenderPromptString(tpl.UserTemplate, vars)

	body := rawBody
	body, _ = sjson.DeleteBytes(body, "prompt_id")
	body, _ = sjson.DeleteBytes(body, "prompt_variables")
	body, _ = sjson.DeleteBytes(body, "variables")

	if strings.TrimSpace(gjson.GetBytes(body, "model").String()) == "" && tpl.DefaultModel != "" {
		if updated, sErr := sjson.SetBytes(body, "model", tpl.DefaultModel); sErr == nil {
			body = updated
		}
	}
	if !gjson.GetBytes(body, "temperature").Exists() && tpl.Temperature != nil {
		if updated, sErr := sjson.SetBytes(body, "temperature", *tpl.Temperature); sErr == nil {
			body = updated
		}
	}
	if !gjson.GetBytes(body, "max_tokens").Exists() && tpl.MaxTokens > 0 {
		if updated, sErr := sjson.SetBytes(body, "max_tokens", tpl.MaxTokens); sErr == nil {
			body = updated
		}
	}

	switch protocol {
	case model.ProtocolAnthropicMessage:
		if renderedSystem != "" {
			existing := strings.TrimSpace(gjson.GetBytes(body, "system").String())
			nextSys := renderedSystem
			if existing != "" {
				nextSys = renderedSystem + "\n\n" + existing
			}
			if updated, sErr := sjson.SetBytes(body, "system", nextSys); sErr == nil {
				body = updated
			}
		}
		if renderedUser != "" {
			body = prependOrAppendUserMessage(body, renderedUser)
		}
	default:
		var msgs []any
		if rawMsgs := gjson.GetBytes(body, "messages"); rawMsgs.IsArray() {
			_ = json.Unmarshal([]byte(rawMsgs.Raw), &msgs)
		}
		if renderedSystem != "" {
			msgs = append([]any{map[string]any{"role": "system", "content": renderedSystem}}, msgs...)
		}
		if renderedUser != "" && len(msgs) <= 1 {
			msgs = append(msgs, map[string]any{"role": "user", "content": renderedUser})
		} else if renderedUser != "" && len(gjson.GetBytes(body, "messages").Array()) == 0 {
			msgs = append(msgs, map[string]any{"role": "user", "content": renderedUser})
		}
		if len(msgs) > 0 {
			if updated, sErr := sjson.SetBytes(body, "messages", msgs); sErr == nil {
				body = updated
			}
		}
	}

	c.Header("X-Switchyard-Prompt", fmt.Sprintf("%s@v%d", tpl.Slug, tpl.Version))
	return body, nil
}

func prependOrAppendUserMessage(body []byte, userText string) []byte {
	var msgs []any
	if rawMsgs := gjson.GetBytes(body, "messages"); rawMsgs.IsArray() {
		_ = json.Unmarshal([]byte(rawMsgs.Raw), &msgs)
	}
	if len(msgs) == 0 {
		msgs = []any{map[string]any{"role": "user", "content": userText}}
		if updated, err := sjson.SetBytes(body, "messages", msgs); err == nil {
			return updated
		}
	}
	return body
}

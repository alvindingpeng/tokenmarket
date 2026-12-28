package relay

import (
	"context"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// applyOutputGuard scans JSON response bodies (OpenAI Chat, Responses, Anthropic Messages)
// when guard_check_output is enabled. Returns modified body and whether the response is blocked.
func applyOutputGuard(ctx context.Context, body []byte, userID uint, userRole model.Role, apiKeyID int, modelName string) ([]byte, bool) {
	if len(body) == 0 {
		return body, false
	}
	check := func(b []byte, path string) ([]byte, bool) {
		val := gjson.GetBytes(b, path)
		if val.Type != gjson.String || val.String() == "" {
			return b, false
		}
		redacted, blocked := op.GuardEvaluateOutput(ctx, val.String(), userID, userRole, apiKeyID, modelName)
		if blocked {
			return nil, true
		}
		if redacted != val.String() {
			if updated, err := sjson.SetBytes(b, path, redacted); err == nil {
				return updated, false
			}
		}
		return b, false
	}

	out := body
	if choices := gjson.GetBytes(out, "choices"); choices.IsArray() {
		for i := range choices.Array() {
			var blocked bool
			for _, sub := range []string{"message.content", "text", "delta.content"} {
				out, blocked = check(out, "choices."+itoa(i)+"."+sub)
				if blocked {
					return nil, true
				}
			}
		}
	}
	if content := gjson.GetBytes(out, "content"); content.IsArray() {
		for i := range content.Array() {
			var blocked bool
			out, blocked = check(out, "content."+itoa(i)+".text")
			if blocked {
				return nil, true
			}
		}
	}
	if outputs := gjson.GetBytes(out, "output"); outputs.IsArray() {
		for i, item := range outputs.Array() {
			if c := item.Get("content"); c.IsArray() {
				for j := range c.Array() {
					var blocked bool
					out, blocked = check(out, "output."+itoa(i)+".content."+itoa(j)+".text")
					if blocked {
						return nil, true
					}
				}
			}
		}
	}
	if deltaText := gjson.GetBytes(out, "delta.text"); deltaText.Type == gjson.String && deltaText.String() != "" {
		var blocked bool
		out, blocked = check(out, "delta.text")
		if blocked {
			return nil, true
		}
	}
	if deltaStr := gjson.GetBytes(out, "delta"); deltaStr.Type == gjson.String && deltaStr.String() != "" {
		var blocked bool
		out, blocked = check(out, "delta")
		if blocked {
			return nil, true
		}
	}
	return out, false
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}

func userRoleForGuard(userID uint) model.Role {
	if userID == 0 {
		return model.RoleUser
	}
	u, err := op.UserGetByID(userID)
	if err != nil {
		return model.RoleUser
	}
	return u.Role
}

func guardBlockMessage(reason string) string {
	if strings.TrimSpace(reason) == "" {
		return "content blocked by safety policy"
	}
	return reason
}

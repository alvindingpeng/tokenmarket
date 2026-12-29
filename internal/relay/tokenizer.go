package relay

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// EstimateTextTokens estimates token count locally using a deterministic Unicode/CJK/code-aware heuristic.
// Used strictly as a fallback when an upstream fails to return authoritative usage metrics.
func EstimateTextTokens(text string) int64 {
	if text == "" {
		return 0
	}
	var cjk float64
	var asciiWordRun int
	var tokens float64
	flushWord := func() {
		if asciiWordRun > 0 {
			tokens += math.Ceil(float64(asciiWordRun) / 4.0)
			asciiWordRun = 0
		}
	}
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			flushWord()
			cjk += 1.5
		case r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'):
			asciiWordRun++
		case unicode.IsSpace(r):
			flushWord()
		case r < utf8.RuneSelf:
			flushWord()
			tokens += 0.5
		default:
			flushWord()
			tokens += 1.0
		}
	}
	flushWord()
	total := int64(math.Ceil(tokens + cjk))
	if total < 1 {
		return 1
	}
	return total
}

func estimateContentResult(val gjson.Result) int64 {
	switch {
	case val.Type == gjson.String:
		s := val.String()
		if strings.HasPrefix(s, "data:image/") {
			return 85
		}
		return EstimateTextTokens(s)
	case val.IsArray():
		var total int64
		val.ForEach(func(_, part gjson.Result) bool {
			t := part.Get("type").String()
			if t == "image_url" || t == "image" || t == "input_image" {
				total += 85
				return true
			}
			if txt := part.Get("text"); txt.Type == gjson.String {
				total += EstimateTextTokens(txt.String())
			} else if t == "tool_use" {
				if n := part.Get("name"); n.Type == gjson.String {
					total += EstimateTextTokens(n.String())
				}
				if inp := part.Get("input"); inp.Exists() {
					total += EstimateTextTokens(inp.Raw)
				}
			} else if t == "tool_result" {
				if c := part.Get("content"); c.Exists() {
					total += estimateContentResult(c)
				}
			} else if part.Type == gjson.String {
				total += EstimateTextTokens(part.String())
			}
			return true
		})
		return total
	default:
		return 0
	}
}

// EstimateRequestInputTokens estimates prompt tokens across OpenAI Chat, Responses, and Anthropic Messages bodies.
func EstimateRequestInputTokens(rawBody []byte) int64 {
	if len(rawBody) == 0 || !gjson.ValidBytes(rawBody) {
		return 0
	}
	var total int64
	if sys := gjson.GetBytes(rawBody, "system"); sys.Exists() {
		total += estimateContentResult(sys) + 4
	}
	if inst := gjson.GetBytes(rawBody, "instructions"); inst.Exists() {
		total += estimateContentResult(inst) + 4
	}
	if p := gjson.GetBytes(rawBody, "prompt"); p.Exists() {
		total += estimateContentResult(p)
	}
	if inp := gjson.GetBytes(rawBody, "input"); inp.Exists() {
		if inp.Type == gjson.String {
			total += EstimateTextTokens(inp.String())
		} else if inp.IsArray() {
			inp.ForEach(func(_, item gjson.Result) bool {
				if item.Type == gjson.String {
					total += EstimateTextTokens(item.String()) + 2
					return true
				}
				var itemTokens int64
				if c := item.Get("content"); c.Exists() {
					itemTokens += estimateContentResult(c)
				}
				if out := item.Get("output"); out.Exists() {
					itemTokens += estimateContentResult(out)
				}
				if args := item.Get("arguments"); args.Exists() {
					if name := item.Get("name"); name.Type == gjson.String {
						itemTokens += EstimateTextTokens(name.String())
					}
					if args.Type == gjson.String {
						itemTokens += EstimateTextTokens(args.String())
					} else {
						itemTokens += EstimateTextTokens(args.Raw)
					}
				}
				if sum := item.Get("summary"); sum.Exists() {
					itemTokens += estimateContentResult(sum)
				}
				if nestedIn := item.Get("input"); nestedIn.Exists() {
					if nestedIn.Type == gjson.String {
						itemTokens += EstimateTextTokens(nestedIn.String())
					} else {
						itemTokens += EstimateTextTokens(nestedIn.Raw)
					}
				}
				if itemTokens > 0 || item.IsObject() {
					total += itemTokens + 4
				}
				return true
			})
		}
	}
	if msgs := gjson.GetBytes(rawBody, "messages"); msgs.IsArray() {
		msgs.ForEach(func(_, m gjson.Result) bool {
			total += 4 // framing per message
			total += estimateContentResult(m.Get("content"))
			if tc := m.Get("tool_calls"); tc.IsArray() {
				total += EstimateTextTokens(tc.Raw)
			}
			return true
		})
		total += 3 // assistant priming
	}
	if tools := gjson.GetBytes(rawBody, "tools"); tools.IsArray() && len(tools.Array()) > 0 {
		total += EstimateTextTokens(tools.Raw)
	}
	if sysInst := gjson.GetBytes(rawBody, "systemInstruction"); sysInst.Exists() {
		total += estimateGeminiParts(sysInst.Get("parts")) + 4
	} else if sysInst := gjson.GetBytes(rawBody, "system_instruction"); sysInst.Exists() {
		total += estimateGeminiParts(sysInst.Get("parts")) + 4
	}
	if contents := gjson.GetBytes(rawBody, "contents"); contents.IsArray() {
		contents.ForEach(func(_, item gjson.Result) bool {
			total += 4
			total += estimateGeminiParts(item.Get("parts"))
			return true
		})
	}
	return total
}

func estimateGeminiParts(parts gjson.Result) int64 {
	if !parts.IsArray() {
		return 0
	}
	var total int64
	parts.ForEach(func(_, part gjson.Result) bool {
		if txt := part.Get("text"); txt.Type == gjson.String {
			total += EstimateTextTokens(txt.String())
		}
		if part.Get("inlineData").Exists() || part.Get("inline_data").Exists() {
			total += 85
		}
		if fc := part.Get("functionCall"); fc.Exists() {
			total += EstimateTextTokens(fc.Raw)
		}
		if fr := part.Get("functionResponse"); fr.Exists() {
			total += EstimateTextTokens(fr.Raw)
		}
		return true
	})
	return total
}

// EstimateResponseOutputTokens estimates completion tokens from OpenAI Chat, Responses, Anthropic, or raw text bodies.
func EstimateResponseOutputTokens(responseBody string) int64 {
	if strings.TrimSpace(responseBody) == "" {
		return 0
	}
	if !gjson.Valid(responseBody) {
		return EstimateTextTokens(responseBody)
	}
	var total int64
	if choices := gjson.Get(responseBody, "choices"); choices.IsArray() {
		choices.ForEach(func(_, ch gjson.Result) bool {
			if msg := ch.Get("message"); msg.Exists() {
				total += estimateContentResult(msg.Get("content"))
				if r := msg.Get("reasoning_content"); r.Type == gjson.String {
					total += EstimateTextTokens(r.String())
				}
				if tc := msg.Get("tool_calls"); tc.IsArray() {
					total += EstimateTextTokens(tc.Raw)
				}
			}
			if txt := ch.Get("text"); txt.Type == gjson.String {
				total += EstimateTextTokens(txt.String())
			}
			return true
		})
		if total > 0 {
			return total
		}
	}
	if content := gjson.Get(responseBody, "content"); content.IsArray() {
		content.ForEach(func(_, block gjson.Result) bool {
			if txt := block.Get("text"); txt.Type == gjson.String {
				total += EstimateTextTokens(txt.String())
			}
			if th := block.Get("thinking"); th.Type == gjson.String {
				total += EstimateTextTokens(th.String())
			}
			if inp := block.Get("input"); inp.Exists() && block.Get("type").String() == "tool_use" {
				total += EstimateTextTokens(inp.Raw)
			}
			return true
		})
		if total > 0 {
			return total
		}
	}
	if outputs := gjson.Get(responseBody, "output"); outputs.IsArray() {
		outputs.ForEach(func(_, item gjson.Result) bool {
			total += estimateContentResult(item.Get("content"))
			if args := item.Get("arguments"); args.Type == gjson.String {
				total += EstimateTextTokens(args.String())
			}
			return true
		})
		if total > 0 {
			return total
		}
	}
	return 0
}

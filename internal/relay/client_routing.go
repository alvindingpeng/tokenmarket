package relay

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ClientProviderPref mirrors OpenRouter-style `provider` routing hints in request JSON.
type ClientProviderPref struct {
	Order  []string `json:"order,omitempty"`
	Ignore []string `json:"ignore,omitempty"`
	Sort   string   `json:"sort,omitempty"`
}

// ClientRoutingHints holds parsed `models` fallback chain and `provider` preferences,
// plus the cleaned request body with those gateway-only fields stripped.
type ClientRoutingHints struct {
	FallbackModels []string
	Provider       ClientProviderPref
	CleanBody      []byte
}

const maxClientFallbackModels = 5

// ParseClientRoutingHints extracts optional `models` and `provider` fields from JSON bodies
// and strips them so strict upstreams do not reject unknown parameters.
func ParseClientRoutingHints(body []byte) ClientRoutingHints {
	hints := ClientRoutingHints{CleanBody: body}
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return hints
	}

	cleaned := body
	if modelsRes := gjson.GetBytes(body, "models"); modelsRes.Exists() && modelsRes.IsArray() {
		seen := make(map[string]bool)
		for _, el := range modelsRes.Array() {
			name := strings.TrimSpace(el.String())
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			hints.FallbackModels = append(hints.FallbackModels, name)
			if len(hints.FallbackModels) >= maxClientFallbackModels {
				break
			}
		}
		if updated, err := sjson.DeleteBytes(cleaned, "models"); err == nil {
			cleaned = updated
		}
	}

	if provRes := gjson.GetBytes(body, "provider"); provRes.Exists() && provRes.IsObject() {
		var pref ClientProviderPref
		if err := json.Unmarshal([]byte(provRes.Raw), &pref); err == nil {
			pref.Sort = strings.ToLower(strings.TrimSpace(pref.Sort))
			pref.Order = cleanLowerSlice(pref.Order)
			pref.Ignore = cleanLowerSlice(pref.Ignore)
			hints.Provider = pref
		}
		if updated, err := sjson.DeleteBytes(cleaned, "provider"); err == nil {
			cleaned = updated
		}
	}

	hints.CleanBody = cleaned
	return hints
}

func cleanLowerSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.ToLower(strings.TrimSpace(s)); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// providerSortToRoutingPreference maps client provider.sort to Switchyard routing preference.
func providerSortToRoutingPreference(sortKey string) string {
	switch strings.ToLower(strings.TrimSpace(sortKey)) {
	case "price":
		return model.RoutingPreferencePrice
	case "latency":
		return model.RoutingPreferenceLatency
	case "throughput", "success", "reliability":
		return model.RoutingPreferenceSuccess
	default:
		return ""
	}
}

// applyClientProviderPref filters group.Items by provider.ignore and reorders by provider.order
// on a shallow copy so shared group state is never mutated.
func applyClientProviderPref(group model.Group, pref ClientProviderPref) model.Group {
	if pref.Sort != "" {
		if mapped := providerSortToRoutingPreference(pref.Sort); mapped != "" {
			group = effectiveGroupForRequest(group, mapped)
		}
	}
	if len(pref.Ignore) == 0 && len(pref.Order) == 0 {
		return group
	}

	orderIdx := make(map[string]int, len(pref.Order))
	for i, name := range pref.Order {
		orderIdx[name] = i
	}

	matchChannel := func(item model.GroupItem, names []string) (int, bool) {
		grant, err := op.ChannelGrantForRouting(item.ChannelGrantID)
		if err != nil || grant.ChannelModel == nil {
			return -1, false
		}
		ch, err := op.ChannelGet(grant.ChannelModel.ChannelID)
		if err != nil {
			return -1, false
		}
		chName := strings.ToLower(strings.TrimSpace(ch.Name))
		chType := strings.ToLower(strings.TrimSpace(string(ch.Dialect)))
		for i, n := range names {
			if n == chName || n == chType || strings.Contains(chName, n) {
				return i, true
			}
		}
		return -1, false
	}

	filtered := make([]model.GroupItem, 0, len(group.Items))
	type orderedItem struct {
		item model.GroupItem
		rank int
		orig int
	}
	ranked := make([]orderedItem, 0, len(group.Items))
	for i, item := range group.Items {
		if len(pref.Ignore) > 0 {
			if _, hit := matchChannel(item, pref.Ignore); hit {
				continue
			}
		}
		rank := len(pref.Order) + 1
		if len(pref.Order) > 0 {
			if idx, hit := matchChannel(item, pref.Order); hit {
				rank = idx
			}
		}
		ranked = append(ranked, orderedItem{item: item, rank: rank, orig: i})
	}
	if len(pref.Order) > 0 {
		slices.SortStableFunc(ranked, func(a, b orderedItem) int {
			if a.rank != b.rank {
				return a.rank - b.rank
			}
			return a.orig - b.orig
		})
	}
	for _, r := range ranked {
		filtered = append(filtered, r.item)
	}
	group.Items = filtered
	return group
}

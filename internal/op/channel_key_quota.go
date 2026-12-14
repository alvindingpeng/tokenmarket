package op

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm/clause"
)

const (
	keyUsageBucketSeconds = int64(300) // 5-minute buckets for accurate rolling 5h/24h/7d windows
	keyUsageRetentionDays = 35
	defaultQuotaGuardPct  = 95
)

type keyUsageBucketID struct {
	keyID       int
	bucketStart int64
}

var (
	keyUsageMu          sync.Mutex
	keyUsageFingerprint string
	keyUsageBuckets     = make(map[keyUsageBucketID]model.ChannelKeyUsageBucket)
	keyUsageDirty       = make(map[keyUsageBucketID]struct{})
	keyProbedDeltaUSD   = make(map[int]float64)
)

// ChannelKeyQuotaWindowStatus describes computed usage and remaining headroom for one quota window.
type ChannelKeyQuotaWindowStatus struct {
	Window       string     `json:"window"`
	Used         float64    `json:"used"`
	Limit        float64    `json:"limit"`
	Remaining    float64    `json:"remaining"`
	Ratio        float64    `json:"ratio"`
	GuardReached bool       `json:"guard_reached"`
	ResetAt      *time.Time `json:"reset_at,omitempty"`
}

// ChannelKeyQuotaStatus summarizes a ChannelKey's local rolling budget guard and latest probed balance.
type ChannelKeyQuotaStatus struct {
	KeyID              int                          `json:"key_id"`
	KeyName            string                       `json:"key_name"`
	Enabled            bool                         `json:"enabled"`
	Configured         bool                         `json:"configured"`
	Unit               string                       `json:"unit,omitempty"`
	GuardPercent       int                          `json:"guard_percent"`
	Strict             bool                         `json:"strict"`
	GuardReached       bool                         `json:"guard_reached"`
	Exhausted          bool                         `json:"exhausted"`
	Source             string                       `json:"source,omitempty"` // "local" | "probed" | "hybrid" | ""
	RemainingRatio     float64                      `json:"remaining_ratio"`
	EffectiveRemaining float64                      `json:"effective_remaining"`
	HasKnownLimit      bool                         `json:"has_known_limit"`
	Primary            *ChannelKeyQuotaWindowStatus `json:"primary,omitempty"`
	Secondary          *ChannelKeyQuotaWindowStatus `json:"secondary,omitempty"`
	ProbedBalance      *float64                     `json:"probed_balance,omitempty"`
	ProbedLimit        *float64                     `json:"probed_limit,omitempty"`
	ProbedUsed         *float64                     `json:"probed_used,omitempty"`
	ProbedCurrency     string                       `json:"probed_currency,omitempty"`
	ProbedAt           *time.Time                   `json:"probed_at,omitempty"`
	ProbedResetAt      *time.Time                   `json:"probed_reset_at,omitempty"`
	ProbedDetail       string                       `json:"probed_detail,omitempty"`
	ProbedError        string                       `json:"probed_error,omitempty"`
	DisabledUntil      *time.Time                   `json:"disabled_until,omitempty"`
	ResetAt            *time.Time                   `json:"reset_at,omitempty"`
}

func alignUsageBucketStart(t time.Time) int64 {
	sec := t.Unix()
	if sec < 0 {
		return 0
	}
	return (sec / keyUsageBucketSeconds) * keyUsageBucketSeconds
}

// syncUsageCacheFingerprintLocked resets in-memory bucket caches if the backing database changed (e.g. test DB swap).
func syncUsageCacheFingerprintLocked() {
	fp := db.Fingerprint()
	if fp != keyUsageFingerprint {
		clear(keyUsageBuckets)
		clear(keyUsageDirty)
		clear(keyProbedDeltaUSD)
		keyUsageFingerprint = fp
	}
}

func resetChannelKeyProbedDelta(channelKeyID int) {
	keyUsageMu.Lock()
	defer keyUsageMu.Unlock()
	syncUsageCacheFingerprintLocked()
	delete(keyProbedDeltaUSD, channelKeyID)
}

func purgeChannelKeyUsageMemory(keyIDs []int) {
	if len(keyIDs) == 0 {
		return
	}
	drop := make(map[int]struct{}, len(keyIDs))
	for _, id := range keyIDs {
		drop[id] = struct{}{}
	}
	keyUsageMu.Lock()
	defer keyUsageMu.Unlock()
	for k := range keyUsageBuckets {
		if _, ok := drop[k.keyID]; ok {
			delete(keyUsageBuckets, k)
		}
	}
	for k := range keyUsageDirty {
		if _, ok := drop[k.keyID]; ok {
			delete(keyUsageDirty, k)
		}
	}
	for id := range drop {
		delete(keyProbedDeltaUSD, id)
	}
}

func purgeChannelKeyUsageDB(ctx context.Context, keyIDs []int) {
	if len(keyIDs) == 0 {
		return
	}
	purgeChannelKeyUsageMemory(keyIDs)
	if conn := db.GetDB(); conn != nil {
		_ = conn.WithContext(ctx).Where("channel_key_id IN ?", keyIDs).Delete(&model.ChannelKeyUsageBucket{}).Error
	}
}

func channelKeyUsageRefreshCache(ctx context.Context) error {
	conn := db.GetDB()
	if conn == nil {
		return nil
	}
	cutoff := time.Now().AddDate(0, 0, -keyUsageRetentionDays).Unix()
	var rows []model.ChannelKeyUsageBucket
	if err := conn.WithContext(ctx).Where("bucket_start >= ?", cutoff).Find(&rows).Error; err != nil {
		return err
	}
	keyUsageMu.Lock()
	defer keyUsageMu.Unlock()
	keyUsageFingerprint = db.Fingerprint()
	clear(keyUsageBuckets)
	clear(keyUsageDirty)
	clear(keyProbedDeltaUSD)
	for _, row := range rows {
		keyUsageBuckets[keyUsageBucketID{keyID: row.ChannelKeyID, bucketStart: row.BucketStart}] = row
	}
	return nil
}

// RecordChannelKeyUsageBucket records request/token/cost usage for a channel key into the 5-minute rolling bucket cache.
func RecordChannelKeyUsageBucket(channelKeyID int, now time.Time, metrics model.StatsMetrics) {
	if channelKeyID <= 0 {
		return
	}
	tokens := metrics.InputToken + metrics.OutputToken
	costUSD := metrics.InputCost + metrics.OutputCost
	if metrics.RequestSuccess <= 0 && tokens <= 0 && costUSD <= 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	bucketStart := alignUsageBucketStart(now)
	bk := keyUsageBucketID{keyID: channelKeyID, bucketStart: bucketStart}

	keyUsageMu.Lock()
	defer keyUsageMu.Unlock()
	syncUsageCacheFingerprintLocked()
	b := keyUsageBuckets[bk]
	if b.ChannelKeyID == 0 {
		b.ChannelKeyID = channelKeyID
		b.BucketStart = bucketStart
	}
	b.Requests += metrics.RequestSuccess
	b.Tokens += tokens
	b.CostUSD += costUSD
	keyUsageBuckets[bk] = b
	keyUsageDirty[bk] = struct{}{}
	if costUSD > 0 {
		keyProbedDeltaUSD[channelKeyID] += costUSD
	}
}

// ChannelKeyUsageSaveDB persists dirty rolling usage buckets using a single idempotent upsert statement.
func ChannelKeyUsageSaveDB(ctx context.Context) error {
	conn := db.GetDB()
	if conn == nil {
		return nil
	}
	keyUsageMu.Lock()
	syncUsageCacheFingerprintLocked()
	if len(keyUsageDirty) == 0 {
		keyUsageMu.Unlock()
		return nil
	}
	rows := make([]model.ChannelKeyUsageBucket, 0, len(keyUsageDirty))
	keys := make([]keyUsageBucketID, 0, len(keyUsageDirty))
	for k := range keyUsageDirty {
		if b, ok := keyUsageBuckets[k]; ok {
			rows = append(rows, b)
			keys = append(keys, k)
		}
		delete(keyUsageDirty, k)
	}
	keyUsageMu.Unlock()

	if len(rows) == 0 {
		return nil
	}
	const batchSize = 200
	for start := 0; start < len(rows); start += batchSize {
		end := min(start+batchSize, len(rows))
		batch := rows[start:end]
		if err := conn.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "channel_key_id"}, {Name: "bucket_start"}},
			DoUpdates: clause.AssignmentColumns([]string{"requests", "tokens", "cost_usd"}),
		}).Create(&batch).Error; err != nil {
			keyUsageMu.Lock()
			if db.Fingerprint() == keyUsageFingerprint {
				for _, k := range keys[start:] {
					keyUsageDirty[k] = struct{}{}
				}
			}
			keyUsageMu.Unlock()
			return err
		}
	}
	return nil
}

// ChannelKeyUsageRetentionRun deletes rolling usage buckets older than keyUsageRetentionDays.
func ChannelKeyUsageRetentionRun(ctx context.Context) (int64, error) {
	cutoff := time.Now().AddDate(0, 0, -keyUsageRetentionDays).Unix()
	keyUsageMu.Lock()
	syncUsageCacheFingerprintLocked()
	for k := range keyUsageBuckets {
		if k.bucketStart < cutoff {
			delete(keyUsageBuckets, k)
			delete(keyUsageDirty, k)
		}
	}
	keyUsageMu.Unlock()

	conn := db.GetDB()
	if conn == nil {
		return 0, nil
	}
	res := conn.WithContext(ctx).Where("bucket_start < ?", cutoff).Delete(&model.ChannelKeyUsageBucket{})
	return res.RowsAffected, res.Error
}

func effectiveQuotaGuardPercent(raw int) int {
	if raw <= 0 || raw > 100 {
		return defaultQuotaGuardPct
	}
	return raw
}

func quotaWindowBounds(window string, now time.Time) (start time.Time, rollingDur time.Duration, hasBound bool) {
	switch window {
	case model.QuotaWindow5H:
		dur := 5 * time.Hour
		return now.Add(-dur), dur, true
	case model.QuotaWindow24H:
		dur := 24 * time.Hour
		return now.Add(-dur), dur, true
	case model.QuotaWindow7D:
		dur := 7 * 24 * time.Hour
		return now.Add(-dur), dur, true
	case model.QuotaWindowMonthly:
		startOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		return startOfMonth, 0, true
	default: // QuotaWindowTotal or empty
		return time.Time{}, 0, false
	}
}

func metricValueFromBucket(b model.ChannelKeyUsageBucket, unit string) float64 {
	switch unit {
	case model.QuotaUnitTokens:
		return float64(b.Tokens)
	case model.QuotaUnitRequests:
		return float64(b.Requests)
	default: // usd
		return b.CostUSD
	}
}

func evaluateQuotaWindow(keyID int, unit, window string, limit, usedOffset float64, anchorAt *time.Time, guardPct int, now time.Time) ChannelKeyQuotaWindowStatus {
	if window == "" {
		window = model.QuotaWindowTotal
	}
	winStart, rollingDur, hasBound := quotaWindowBounds(window, now)

	// Anchor calibration stays active only while the anchor falls inside (at or after) the current window start.
	useAnchor := anchorAt != nil && (!hasBound || !anchorAt.Before(winStart))
	effectiveStart := winStart
	if useAnchor {
		effectiveStart = *anchorAt
	}

	var startBucket int64
	if !effectiveStart.IsZero() {
		startBucket = alignUsageBucketStart(effectiveStart)
	}
	nowBucket := alignUsageBucketStart(now)

	var bucketSum float64
	earliestBucket := int64(0)

	keyUsageMu.Lock()
	syncUsageCacheFingerprintLocked()
	for k, b := range keyUsageBuckets {
		if k.keyID != keyID {
			continue
		}
		if k.bucketStart > nowBucket {
			continue
		}
		if startBucket > 0 && k.bucketStart < startBucket {
			continue
		}
		val := metricValueFromBucket(b, unit)
		if val > 0 {
			bucketSum += val
			if earliestBucket == 0 || k.bucketStart < earliestBucket {
				earliestBucket = k.bucketStart
			}
		}
	}
	keyUsageMu.Unlock()

	used := bucketSum
	if useAnchor || !hasBound {
		used += math.Max(0, usedOffset)
	}
	remaining := math.Max(0, limit-used)
	ratio := 0.0
	if limit > 0 {
		ratio = math.Min(1, math.Max(0, remaining/limit))
	}
	guardCap := limit * float64(guardPct) / 100.0
	guardReached := limit > 0 && used >= guardCap-1e-9

	var resetAt *time.Time
	switch {
	case window == model.QuotaWindowMonthly:
		nextMonth := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location())
		resetAt = &nextMonth
	case rollingDur > 0:
		if earliestBucket > 0 {
			r := time.Unix(earliestBucket, 0).Add(rollingDur)
			resetAt = &r
		} else if useAnchor && math.Max(0, usedOffset) > 0 {
			r := anchorAt.Add(rollingDur)
			resetAt = &r
		}
	}

	return ChannelKeyQuotaWindowStatus{
		Window:       window,
		Used:         used,
		Limit:        limit,
		Remaining:    remaining,
		Ratio:        ratio,
		GuardReached: guardReached,
		ResetAt:      resetAt,
	}
}

// ChannelKeyQuotaSnapshot computes real-time local rolling quota and probed balance status for a ChannelKey.
func ChannelKeyQuotaSnapshot(key model.ChannelKey, now time.Time) ChannelKeyQuotaStatus {
	if now.IsZero() {
		now = time.Now()
	}
	guardPct := effectiveQuotaGuardPercent(key.QuotaGuardPercent)
	strict := key.QuotaStrict == nil || *key.QuotaStrict
	unit := key.QuotaUnit
	if unit == "" {
		unit = model.QuotaUnitUSD
	}

	status := ChannelKeyQuotaStatus{
		KeyID:          key.ID,
		KeyName:        key.Name,
		Enabled:        key.Enabled,
		Unit:           unit,
		GuardPercent:   guardPct,
		Strict:         strict,
		RemainingRatio: 1.0,
		ProbedBalance:  key.ProbedBalance,
		ProbedLimit:    key.ProbedLimit,
		ProbedUsed:     key.ProbedUsed,
		ProbedCurrency: key.ProbedCurrency,
		ProbedAt:       key.ProbedAt,
		ProbedResetAt:  key.ProbedResetAt,
		ProbedDetail:   key.ProbedDetail,
		ProbedError:    key.ProbedError,
		DisabledUntil:  key.DisabledUntil,
	}

	hasLocal := false
	localRatio := 1.0
	localGuard := false
	var localRemaining float64
	var localReset *time.Time

	if key.QuotaLimit > 0 {
		hasLocal = true
		p := evaluateQuotaWindow(key.ID, unit, key.QuotaWindow, key.QuotaLimit, key.QuotaUsedOffset, key.QuotaAnchorAt, guardPct, now)
		status.Primary = &p
		localRatio = p.Ratio
		localGuard = p.GuardReached
		localRemaining = p.Remaining
		localReset = p.ResetAt
	}
	if key.QuotaSecondaryLimit > 0 && key.QuotaSecondaryWindow != "" {
		hasLocal = true
		s := evaluateQuotaWindow(key.ID, unit, key.QuotaSecondaryWindow, key.QuotaSecondaryLimit, key.QuotaSecondaryUsedOffset, key.QuotaAnchorAt, guardPct, now)
		status.Secondary = &s
		if status.Primary == nil || s.Ratio < localRatio {
			localRatio = s.Ratio
			localRemaining = s.Remaining
		}
		if s.GuardReached {
			localGuard = true
			if s.ResetAt != nil && (localReset == nil || s.ResetAt.After(*localReset)) {
				localReset = s.ResetAt
			}
		} else if localReset == nil {
			localReset = s.ResetAt
		}
	}

	hasProbed := key.ProbedAt != nil && key.ProbedError == "" && key.ProbedBalance != nil
	probedGuard := false
	probedRatio := 1.0
	hasProbedLimit := false
	var effectiveProbedRem float64

	if hasProbed {
		delta := 0.0
		if key.ProbedCurrency == "" || strings.EqualFold(key.ProbedCurrency, "USD") {
			keyUsageMu.Lock()
			syncUsageCacheFingerprintLocked()
			delta = keyProbedDeltaUSD[key.ID]
			keyUsageMu.Unlock()
		}
		effectiveProbedRem = math.Max(0, *key.ProbedBalance-delta)
		status.ProbedBalance = &effectiveProbedRem

		var knownLimit float64
		if key.ProbedLimit != nil && *key.ProbedLimit > 0 {
			knownLimit = *key.ProbedLimit
		} else if key.ProbedUsed != nil && *key.ProbedUsed > 0 {
			knownLimit = *key.ProbedBalance + *key.ProbedUsed
		} else if unit == model.QuotaUnitUSD && key.QuotaLimit > 0 {
			knownLimit = key.QuotaLimit
		}

		if knownLimit > 0 {
			hasProbedLimit = true
			probedRatio = math.Min(1, math.Max(0, effectiveProbedRem/knownLimit))
			minReserve := knownLimit * float64(100-guardPct) / 100.0
			probedGuard = effectiveProbedRem <= minReserve+1e-9
		} else {
			probedGuard = effectiveProbedRem <= 1e-9
			if probedGuard {
				probedRatio = 0
			}
		}
	}

	status.Configured = hasLocal || hasProbed
	switch {
	case hasLocal && hasProbed:
		status.Source = "hybrid"
		status.HasKnownLimit = true
		status.GuardReached = localGuard || probedGuard
		if hasProbedLimit {
			status.RemainingRatio = math.Min(localRatio, probedRatio)
		} else {
			status.RemainingRatio = localRatio
		}
		status.EffectiveRemaining = math.Min(localRemaining, effectiveProbedRem)
		status.ResetAt = localReset
		if status.ResetAt == nil {
			status.ResetAt = key.ProbedResetAt
		}
	case hasProbed:
		status.Source = "probed"
		status.HasKnownLimit = hasProbedLimit
		status.GuardReached = probedGuard
		status.RemainingRatio = probedRatio
		status.EffectiveRemaining = effectiveProbedRem
		status.ResetAt = key.ProbedResetAt
	case hasLocal:
		status.Source = "local"
		status.HasKnownLimit = true
		status.GuardReached = localGuard
		status.RemainingRatio = localRatio
		status.EffectiveRemaining = localRemaining
		status.ResetAt = localReset
	default:
		status.Source = ""
		status.RemainingRatio = 1.0
	}

	status.Exhausted = status.GuardReached && strict
	return status
}

// IsChannelKeyQuotaExhausted returns true when a key hit its quota guard threshold and strict protection is enabled.
func IsChannelKeyQuotaExhausted(key model.ChannelKey, now time.Time) bool {
	if key.QuotaLimit <= 0 && key.QuotaSecondaryLimit <= 0 && (key.ProbedAt == nil || key.ProbedError != "" || key.ProbedBalance == nil) {
		return false
	}
	return ChannelKeyQuotaSnapshot(key, now).Exhausted
}

// ChannelKeyQuotaStatusList returns real-time quota & probed balance snapshots for every key in a channel.
func ChannelKeyQuotaStatusList(channelID int, scope model.Scope) ([]ChannelKeyQuotaStatus, error) {
	channel, ok := channelCache.Get(channelID)
	if !ok || !scope.Owns(channel.UserID) {
		return nil, fmt.Errorf("channel not found")
	}
	now := time.Now()
	keys := ChannelKeysByChannel(channelID)
	sort.Slice(keys, func(i, j int) bool { return keys[i].Name < keys[j].Name })
	out := make([]ChannelKeyQuotaStatus, 0, len(keys))
	for _, k := range keys {
		out = append(out, ChannelKeyQuotaSnapshot(k, now))
	}
	return out, nil
}

func validBalanceProbePreset(preset string) bool {
	switch preset {
	case model.BalanceProbeNone,
		model.BalanceProbeOneAPI,
		model.BalanceProbeOpenRouter,
		model.BalanceProbeDeepSeek,
		model.BalanceProbeMoonshot,
		model.BalanceProbeSiliconFlow,
		model.BalanceProbeOpenDesign,
		model.BalanceProbeCustom:
		return true
	default:
		return false
	}
}

func validQuotaUnit(unit string) bool {
	switch unit {
	case "", model.QuotaUnitUSD, model.QuotaUnitTokens, model.QuotaUnitRequests:
		return true
	default:
		return false
	}
}

func validQuotaWindow(window string) bool {
	switch window {
	case "", model.QuotaWindow5H, model.QuotaWindow24H, model.QuotaWindow7D, model.QuotaWindowMonthly, model.QuotaWindowTotal:
		return true
	default:
		return false
	}
}

func boolPtrEqual(a, b *bool) bool {
	va := a == nil || *a
	vb := b == nil || *b
	return va == vb && (a == nil) == (b == nil)
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}

func keyQuotaConfigChanged(a, b model.ChannelKeyConfig) bool {
	return a.ProbeAccountID != b.ProbeAccountID ||
		a.QuotaUnit != b.QuotaUnit ||
		a.QuotaWindow != b.QuotaWindow ||
		a.QuotaLimit != b.QuotaLimit ||
		a.QuotaGuardPercent != b.QuotaGuardPercent ||
		a.QuotaUsedOffset != b.QuotaUsedOffset ||
		!timePtrEqual(a.QuotaAnchorAt, b.QuotaAnchorAt) ||
		!boolPtrEqual(a.QuotaStrict, b.QuotaStrict) ||
		a.QuotaSecondaryWindow != b.QuotaSecondaryWindow ||
		a.QuotaSecondaryLimit != b.QuotaSecondaryLimit ||
		a.QuotaSecondaryUsedOffset != b.QuotaSecondaryUsedOffset
}

func resolveUpdatedQuotaAnchor(current, requested model.ChannelKeyConfig, now time.Time) *time.Time {
	if requested.QuotaAnchorAt != nil {
		return requested.QuotaAnchorAt
	}
	if requested.QuotaUsedOffset != current.QuotaUsedOffset || requested.QuotaSecondaryUsedOffset != current.QuotaSecondaryUsedOffset {
		if requested.QuotaUsedOffset > 0 || requested.QuotaSecondaryUsedOffset > 0 {
			return &now
		}
		return nil
	}
	return current.QuotaAnchorAt
}

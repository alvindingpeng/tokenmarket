package op

import (
	"fmt"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

const keyModelFailureWindow = 10 * time.Minute

var (
	keyModelFailureMu    sync.Mutex
	keyModelFailureScope = make(map[int]map[int]time.Time) // keyID -> modelID -> lastSeen
)

// ShouldEscalateKeyModelAuthError decides whether a model-scoped 403/permission error
// should trip the key-level breaker or remain isolated to the single model.
//
// Rules:
//   - Single-model channels (<=1 model) have no other models to protect -> escalate immediately.
//   - Multi-model channels (>=2 models): only escalate to key-level breaker once >=2 distinct
//     models on the same key hit 403 within the rolling 10-minute window (confirming a widespread
//     key/account issue rather than a single model lacking permission).
func ShouldEscalateKeyModelAuthError(channelID, keyID, modelID int) bool {
	if channelID <= 0 || keyID <= 0 || modelID <= 0 {
		return true
	}
	// Count how many models exist on this channel (prefer cache, fall back to DB).
	modelCount := 0
	for _, cm := range channelModelCache.GetAll() {
		if cm.ChannelID == channelID {
			modelCount++
		}
	}
	if modelCount == 0 {
		var dbCount int64
		if err := db.GetDB().Model(&model.ChannelModel{}).Where("channel_id = ?", channelID).Count(&dbCount).Error; err == nil {
			modelCount = int(dbCount)
		}
	}
	if modelCount <= 1 {
		return true
	}

	now := time.Now()
	cutoff := now.Add(-keyModelFailureWindow)

	keyModelFailureMu.Lock()
	defer keyModelFailureMu.Unlock()

	perModel := keyModelFailureScope[keyID]
	if perModel == nil {
		perModel = make(map[int]time.Time)
		keyModelFailureScope[keyID] = perModel
	}
	for id, seen := range perModel {
		if seen.Before(cutoff) {
			delete(perModel, id)
		}
	}
	perModel[modelID] = now
	return len(perModel) >= 2
}

// clearKeyModelFailureScopeKey clears all tracked model-scoped failures for a key after a successful request.
func clearKeyModelFailureScopeKey(keyID int) {
	if keyID <= 0 {
		return
	}
	keyModelFailureMu.Lock()
	delete(keyModelFailureScope, keyID)
	keyModelFailureMu.Unlock()
}

// clearKeyModelFailureScopeModel removes a recovered model from all key failure trackers.
func clearKeyModelFailureScopeModel(modelID int) {
	if modelID <= 0 {
		return
	}
	keyModelFailureMu.Lock()
	for keyID, perModel := range keyModelFailureScope {
		delete(perModel, modelID)
		if len(perModel) == 0 {
			delete(keyModelFailureScope, keyID)
		}
	}
	keyModelFailureMu.Unlock()
}

// resetKeyModelFailureTracker clears the in-memory tracker (for isolated tests).
func resetKeyModelFailureTracker() {
	keyModelFailureMu.Lock()
	keyModelFailureScope = make(map[int]map[int]time.Time)
	keyModelFailureMu.Unlock()
}

// maybeEscalateChannelOutageLocked checks whether a model breaker trip reflects a widespread
// channel-wide outage across multiple active models, and if so pauses the channel briefly.
// Caller must hold channelBreakerWriteMu.
//
// Widespread criteria:
//   - At least 2 distinct models on the channel are currently circuit-broken, AND
//   - Broken models account for >= 70% of the channel's active models (broken*10 >= active*7).
//
// Single-model failures never meet this threshold and stay isolated to that model.
func maybeEscalateChannelOutageLocked(channelID int, now time.Time) {
	if channelID <= 0 {
		return
	}
	var models []model.ChannelModel
	if err := db.GetDB().Where("channel_id = ?", channelID).Find(&models).Error; err != nil || len(models) < 2 {
		return
	}

	activeCount := 0
	brokenCount := 0
	for _, m := range models {
		broken := m.DisabledUntil != nil && m.DisabledUntil.After(now)
		if broken {
			brokenCount++
			activeCount++
			continue
		}
		if m.Listed || m.RequestSuccess > 0 || m.RequestFailed > 0 || m.ErrorCount > 0 {
			activeCount++
		}
	}
	if activeCount < 2 || brokenCount < 2 || brokenCount*10 < activeCount*7 {
		return
	}

	minutes := breakerModelMinutes()
	if minutes <= 0 {
		minutes = defaultBreakerModelMinutes
	}
	until := now.Add(time.Duration(minutes) * time.Minute)
	if err := recordChannelPauseLocked(channelID, until); err == nil {
		raiseChannelOutageAlert(channelID, brokenCount, activeCount, until)
	}
}

// recordChannelPauseLocked persists a channel-level pause without shortening an existing longer pause.
// Caller must hold channelBreakerWriteMu.
func recordChannelPauseLocked(channelID int, until time.Time) error {
	var channel model.Channel
	if err := db.GetDB().First(&channel, channelID).Error; err != nil {
		return fmt.Errorf("load channel for pause: %w", err)
	}
	result := db.GetDB().Model(&model.Channel{}).
		Where("id = ? AND (disabled_until IS NULL OR disabled_until < ?)", channelID, until).
		Update("disabled_until", until)
	if result.Error != nil {
		return fmt.Errorf("persist channel pause: %w", result.Error)
	}
	if channel.DisabledUntil != nil && channel.DisabledUntil.After(until) {
		until = *channel.DisabledUntil
	}
	channelStatsNeedUpdateLock.Lock()
	defer channelStatsNeedUpdateLock.Unlock()
	if cached, ok := channelCache.Get(channelID); ok {
		cached.DisabledUntil = &until
		channelCache.Set(channelID, cached)
	} else {
		channel.DisabledUntil = &until
		channelCache.Set(channelID, channel)
	}
	return nil
}

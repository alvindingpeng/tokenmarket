package op

import (
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestBreakerTripsOnlyIncrementOnActualTrip(t *testing.T) {
	opTestDBSetup(t, "breaker_trips.db")
	for key, value := range map[model.SettingKey]string{
		model.SettingKeyBreakerModelThreshold: "5",
		model.SettingKeyBreakerModelMinutes:   "5",
		model.SettingKeyBreakerMaxMinutes:     "60",
	} {
		if err := SettingUpsert(key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}

	channelID := createBreakerTestChannel(t)
	cm := model.ChannelModel{ChannelID: channelID, Name: "gpt-4o", Listed: true}
	if err := db.GetDB().Create(&cm).Error; err != nil {
		t.Fatalf("create model: %v", err)
	}
	channelModelCache.Set(cm.ID, cm)

	// Errors 1..4 must NOT increment breaker_trips or disable the model.
	for i := 1; i <= 4; i++ {
		RecordChannelModelError(cm.ID, "transient")
		var got model.ChannelModel
		if err := db.GetDB().First(&got, cm.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.ErrorCount != i || got.BreakerTrips != 0 || got.DisabledUntil != nil {
			t.Fatalf("error %d: error_count=%d trips=%d disabled=%v, want count=%d trips=0 disabled=nil",
				i, got.ErrorCount, got.BreakerTrips, got.DisabledUntil, i)
		}
	}

	// Error 5 trips the breaker for the FIRST time: trips=1, duration=5m (not 60m!).
	RecordChannelModelError(cm.ID, "transient")
	var first model.ChannelModel
	if err := db.GetDB().First(&first, cm.ID).Error; err != nil {
		t.Fatal(err)
	}
	if first.BreakerTrips != 1 || first.ErrorCount != 0 || first.DisabledUntil == nil {
		t.Fatalf("first trip: %+v", first)
	}
	if dur := time.Until(*first.DisabledUntil).Round(time.Minute); dur != 5*time.Minute {
		t.Fatalf("first trip duration = %v, want 5m", dur)
	}

	// Errors 6..10 trip the breaker a SECOND time: trips=2, duration=10m.
	for i := 0; i < 5; i++ {
		RecordChannelModelError(cm.ID, "transient")
	}
	var second model.ChannelModel
	if err := db.GetDB().First(&second, cm.ID).Error; err != nil {
		t.Fatal(err)
	}
	if second.BreakerTrips != 2 || second.DisabledUntil == nil {
		t.Fatalf("second trip: %+v", second)
	}
	if dur := time.Until(*second.DisabledUntil).Round(time.Minute); dur != 10*time.Minute {
		t.Fatalf("second trip duration = %v, want 10m", dur)
	}
}

func TestWidespreadModelOutageEscalatesToChannelPause(t *testing.T) {
	breakerTestSetup(t)
	channelID := createBreakerTestChannel(t)
	seedChannelCache(t, channelID)

	m1 := model.ChannelModel{ChannelID: channelID, Name: "m1", Listed: true}
	m2 := model.ChannelModel{ChannelID: channelID, Name: "m2", Listed: true}
	m3 := model.ChannelModel{ChannelID: channelID, Name: "m3", Listed: true}
	for _, m := range []*model.ChannelModel{&m1, &m2, &m3} {
		if err := db.GetDB().Create(m).Error; err != nil {
			t.Fatal(err)
		}
		channelModelCache.Set(m.ID, *m)
	}

	// 1 of 3 models broken (33%) -> must NOT pause channel.
	RecordChannelModelError(m1.ID, "transient")
	if ChannelQuotaPaused(channelID) {
		t.Fatal("single broken model must not pause multi-model channel")
	}

	// 2 of 3 models broken (66.7% < 70%) -> still below widespread threshold.
	RecordChannelModelError(m2.ID, "transient")
	if ChannelQuotaPaused(channelID) {
		t.Fatal("2/3 broken models (<70%) should not pause channel yet")
	}

	// 3 of 3 models broken (100% >= 70%) -> widespread outage confirmed, channel pauses!
	RecordChannelModelError(m3.ID, "transient")
	if !ChannelQuotaPaused(channelID) {
		t.Fatal("3/3 broken models (100%) should escalate to channel pause")
	}
}

func TestShouldEscalateKeyModelAuthError(t *testing.T) {
	breakerTestSetup(t)
	channelID := createBreakerTestChannel(t)

	m1 := model.ChannelModel{ChannelID: channelID, Name: "m1", Listed: true}
	m2 := model.ChannelModel{ChannelID: channelID, Name: "m2", Listed: true}
	for _, m := range []*model.ChannelModel{&m1, &m2} {
		if err := db.GetDB().Create(m).Error; err != nil {
			t.Fatal(err)
		}
		channelModelCache.Set(m.ID, *m)
	}

	// Single model hitting 403 repeatedly on a 2-model channel must NOT escalate to key breaker.
	if ShouldEscalateKeyModelAuthError(channelID, 10, m1.ID) {
		t.Fatal("first 403 on single model should not escalate key breaker")
	}
	if ShouldEscalateKeyModelAuthError(channelID, 10, m1.ID) {
		t.Fatal("repeated 403 on same single model should not escalate key breaker")
	}

	// Second distinct model on the same key hitting 403 confirms widespread key issue -> escalate!
	if !ShouldEscalateKeyModelAuthError(channelID, 10, m2.ID) {
		t.Fatal("403 across 2 distinct models on same key must escalate to key breaker")
	}

	// Clearing key resets tracker.
	clearKeyModelFailureScopeKey(10)
	if ShouldEscalateKeyModelAuthError(channelID, 10, m1.ID) {
		t.Fatal("after key reset, single-model 403 should not escalate")
	}
}

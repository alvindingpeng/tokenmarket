package op

import (
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestChannelKeyRollingQuotaAndCalibrationPersistence(t *testing.T) {
	ctx, _, admin := reviewTestEnv(t)
	detail := reviewTestDetail("quota-rolling")
	detail.KeyRotationStrategy = model.KeyRotationQuotaBalance
	detail.Keys = []model.ChannelKeyConfig{
		{
			Name:                     "key-1",
			Key:                      "sk-key-1-secret",
			Enabled:                  true,
			QuotaUnit:                model.QuotaUnitUSD,
			QuotaWindow:              model.QuotaWindow5H,
			QuotaLimit:               10.0,
			QuotaGuardPercent:        90, // Guard trips at $9.00
			QuotaUsedOffset:          4.0,
			QuotaSecondaryWindow:     model.QuotaWindow7D,
			QuotaSecondaryLimit:      50.0,
			QuotaSecondaryUsedOffset: 20.0,
		},
		{
			Name:              "key-2",
			Key:               "sk-key-2-secret",
			Enabled:           true,
			QuotaUnit:         model.QuotaUnitUSD,
			QuotaWindow:       model.QuotaWindow5H,
			QuotaLimit:        10.0,
			QuotaGuardPercent: 95,
		},
	}
	detail.Grants = []model.ChannelGrantConfig{
		{ModelName: "m1", KeyName: "key-1", Protocols: model.ProtocolOpenAIChatCompletion},
		{ModelName: "m1", KeyName: "key-2", Protocols: model.ProtocolOpenAIChatCompletion},
	}
	created, err := ChannelCreate(detail, admin, ctx)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	keys := ChannelKeysByChannel(created.ID)
	var k1, k2 model.ChannelKey
	for _, k := range keys {
		if k.Name == "key-1" {
			k1 = k
		} else {
			k2 = k
		}
	}
	if k1.ID == 0 || k2.ID == 0 {
		t.Fatalf("missing created keys: %+v", keys)
	}

	now := time.Now()
	// Record $5.10 on key-1 (offset 4.0 + 5.10 = $9.10 >= 90% of $10 => strict guard triggers!)
	RecordChannelKeyUsageBucket(k1.ID, now, model.StatsMetrics{RequestSuccess: 2, InputToken: 1000, InputCost: 5.10})
	// Record $2.00 on key-2 (remaining 80%)
	RecordChannelKeyUsageBucket(k2.ID, now, model.StatsMetrics{RequestSuccess: 1, InputToken: 500, InputCost: 2.00})

	// Flush buckets to DB, reload cache as if process restarted, verify values survive.
	if err := ChannelKeyUsageSaveDB(ctx); err != nil {
		t.Fatalf("ChannelKeyUsageSaveDB: %v", err)
	}
	if err := channelKeyUsageRefreshCache(ctx); err != nil {
		t.Fatalf("channelKeyUsageRefreshCache: %v", err)
	}

	snap1 := ChannelKeyQuotaSnapshot(k1, now)
	if !snap1.GuardReached || !snap1.Exhausted {
		t.Fatalf("key-1 should be strictly exhausted ($9.10/$10 at 90%%): %+v", snap1)
	}
	if snap1.Secondary == nil || snap1.Secondary.Used < 25.09 || snap1.Secondary.Used > 25.11 {
		t.Fatalf("key-1 7d secondary used = %+v, want ~25.10", snap1.Secondary)
	}

	avail := AvailableChannelKeys(created.ID)
	if len(avail) != 1 || avail[0].ID != k2.ID {
		t.Fatalf("AvailableChannelKeys = %+v, want only key-2", avail)
	}

	// Verify calibration offset expires cleanly once 5h window rolls past QuotaAnchorAt!
	future := now.Add(6 * time.Hour)
	snap1Future := ChannelKeyQuotaSnapshot(k1, future)
	if snap1Future.Primary == nil || snap1Future.Primary.Used != 0 {
		t.Fatalf("after 6h rolling window, 5h primary should reset to 0, got %+v", snap1Future.Primary)
	}
	// Meanwhile 7d secondary window still has offset 20 + 5.10 = 25.10
	if snap1Future.Secondary == nil || snap1Future.Secondary.Used < 25.09 {
		t.Fatalf("after 6h, 7d secondary should retain 25.10, got %+v", snap1Future.Secondary)
	}
}

func TestChannelQuotaBalanceRotationPrefersHigherRemainingAndAlternatesTies(t *testing.T) {
	ctx, _, admin := reviewTestEnv(t)
	detail := reviewTestDetail("quota-balance-pick")
	detail.KeyRotationStrategy = model.KeyRotationQuotaBalance
	detail.Keys = []model.ChannelKeyConfig{
		{Name: "key-1", Key: "sk-1", Enabled: true, QuotaUnit: model.QuotaUnitUSD, QuotaWindow: model.QuotaWindow5H, QuotaLimit: 10},
		{Name: "key-2", Key: "sk-2", Enabled: true, QuotaUnit: model.QuotaUnitUSD, QuotaWindow: model.QuotaWindow5H, QuotaLimit: 10},
	}
	detail.Grants = []model.ChannelGrantConfig{
		{ModelName: "m1", KeyName: "key-1", Protocols: model.ProtocolOpenAIChatCompletion},
		{ModelName: "m1", KeyName: "key-2", Protocols: model.ProtocolOpenAIChatCompletion},
	}
	created, err := ChannelCreate(detail, admin, ctx)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	avail := AvailableChannelKeys(created.ID)
	if len(avail) != 2 {
		t.Fatalf("want 2 keys, got %d", len(avail))
	}

	// With both at 100% remaining (within 2% tie band), picks alternate cleanly 1:1.
	first := PickChannelKeyForModel(created.ID, 1, model.KeyRotationQuotaBalance, avail)
	second := PickChannelKeyForModel(created.ID, 1, model.KeyRotationQuotaBalance, avail)
	if first == nil || second == nil || first.ID == second.ID {
		t.Fatalf("equal remaining keys should alternate, got %v then %v", first, second)
	}

	// Spend $5 on key-1 (50% left) while key-2 has $9 left (90% left) => always picks key-2.
	var k1, k2 model.ChannelKey
	for _, k := range avail {
		if k.Name == "key-1" {
			k1 = k
		} else {
			k2 = k
		}
	}
	RecordChannelKeyUsageBucket(k1.ID, time.Now(), model.StatsMetrics{RequestSuccess: 1, InputCost: 5.0})
	RecordChannelKeyUsageBucket(k2.ID, time.Now(), model.StatsMetrics{RequestSuccess: 1, InputCost: 1.0})

	for i := 0; i < 4; i++ {
		picked := PickChannelKeyForModel(created.ID, 1, model.KeyRotationQuotaBalance, avail)
		if picked == nil || picked.ID != k2.ID {
			t.Fatalf("iter %d: picked %v, want key-2 with higher remaining ratio", i, picked)
		}
	}
}

func TestStrictQuotaExhaustionExcludesChannelFromGroupRouting(t *testing.T) {
	ctx, _, admin := reviewTestEnv(t)

	// Channel A: single key strictly capped at $1.00 (95% guard = $0.95)
	chADetail := reviewTestDetail("strict-ch-a")
	chADetail.Keys = []model.ChannelKeyConfig{
		{Name: "key-a", Key: "sk-a", Enabled: true, QuotaUnit: model.QuotaUnitUSD, QuotaWindow: model.QuotaWindow5H, QuotaLimit: 1.0, QuotaGuardPercent: 95},
	}
	chADetail.Grants = []model.ChannelGrantConfig{
		{ModelName: "m1", KeyName: "key-a", Protocols: model.ProtocolOpenAIChatCompletion},
	}
	chA, err := ChannelCreate(chADetail, admin, ctx)
	if err != nil {
		t.Fatalf("create chA: %v", err)
	}
	if err := ChannelModelListingUpdate(chA.ID, []ChannelModelListing{
		{Name: chADetail.Models[0], Listed: true, SupplyPrice: model.LLMPrice{Input: 1}},
	}, admin, ctx); err != nil {
		t.Fatalf("list chA: %v", err)
	}
	if _, err := ChannelPublish(chA.ID, true, admin, ctx); err != nil {
		t.Fatalf("publish chA: %v", err)
	}

	// Channel B: fallback channel in the same group
	chBDetail := reviewTestDetail("fallback-ch-b")
	chBDetail.Keys = []model.ChannelKeyConfig{
		{Name: "key-b", Key: "sk-b", Enabled: true},
	}
	chBDetail.Grants = []model.ChannelGrantConfig{
		{ModelName: "m1", KeyName: "key-b", Protocols: model.ProtocolOpenAIChatCompletion},
	}
	chB, err := ChannelCreate(chBDetail, admin, ctx)
	if err != nil {
		t.Fatalf("create chB: %v", err)
	}
	if err := ChannelModelListingUpdate(chB.ID, []ChannelModelListing{
		{Name: chBDetail.Models[0], Listed: true, SupplyPrice: model.LLMPrice{Input: 2}},
	}, admin, ctx); err != nil {
		t.Fatalf("list chB: %v", err)
	}
	if _, err := ChannelPublish(chB.ID, true, admin, ctx); err != nil {
		t.Fatalf("publish chB: %v", err)
	}

	cands := ChannelGrantCandidates(admin)
	var grantA, grantB int
	for _, c := range cands {
		if c.ChannelID == chA.ID {
			grantA = c.ID
		} else if c.ChannelID == chB.ID {
			grantB = c.ID
		}
	}
	if grantA == 0 || grantB == 0 {
		t.Fatalf("missing grants: grantA=%d grantB=%d", grantA, grantB)
	}

	grp, err := GroupCreate(&model.GroupCreateRequest{
		Name: "quota-failover-group",
		Mode: model.GroupModeScore,
		Items: []model.GroupItemInput{
			{ChannelGrantID: grantA},
			{ChannelGrantID: grantB},
		},
	}, admin, ctx)
	if err != nil {
		t.Fatalf("GroupCreate: %v", err)
	}

	// Exhaust Channel A's key ($0.96 >= $0.95 guard)
	keyA := ChannelKeysByChannel(chA.ID)[0]
	RecordChannelKeyUsageBucket(keyA.ID, time.Now(), model.StatsMetrics{RequestSuccess: 1, InputCost: 0.96})

	routed, err := GroupGetByName(grp.Name, admin.ID)
	if err != nil {
		t.Fatalf("GroupGetByName: %v", err)
	}
	if len(routed.Items) != 1 || routed.Items[0].ChannelID != chB.ID {
		t.Fatalf("routed items after strict guard = %+v, want only Channel B (%d)", routed.Items, chB.ID)
	}
}

func TestChannelKeySoftModeAllowsFallbackWhenExplicitlyDisabledStrict(t *testing.T) {
	ctx, _, admin := reviewTestEnv(t)
	strictFalse := false
	detail := reviewTestDetail("soft-mode")
	detail.KeyRotationStrategy = model.KeyRotationQuotaBalance
	detail.Keys = []model.ChannelKeyConfig{
		{Name: "key-1", Key: "sk-1", Enabled: true, QuotaUnit: model.QuotaUnitUSD, QuotaWindow: model.QuotaWindow5H, QuotaLimit: 1.0, QuotaStrict: &strictFalse},
	}
	detail.Grants = []model.ChannelGrantConfig{
		{ModelName: "m1", KeyName: "key-1", Protocols: model.ProtocolOpenAIChatCompletion},
	}
	created, err := ChannelCreate(detail, admin, ctx)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	k1 := ChannelKeysByChannel(created.ID)[0]
	RecordChannelKeyUsageBucket(k1.ID, time.Now(), model.StatsMetrics{RequestSuccess: 1, InputCost: 1.5})

	snap := ChannelKeyQuotaSnapshot(k1, time.Now())
	if !snap.GuardReached || snap.Exhausted {
		t.Fatalf("soft mode should set GuardReached=true Exhausted=false, got %+v", snap)
	}
	avail := AvailableChannelKeys(created.ID)
	if len(avail) != 1 {
		t.Fatalf("soft mode should keep key in AvailableChannelKeys, got %d", len(avail))
	}
}

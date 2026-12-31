package op

import (
	"context"
	"fmt"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
)

func InitCache() error {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	runStep := func(name string, fn func(context.Context) error) error {
		stepStart := time.Now()
		err := fn(ctx)
		if elapsed := time.Since(stepStart); elapsed > 2*time.Second {
			log.Warnf("cache init slow step: %s took %s", name, elapsed.Round(time.Millisecond))
		}
		if err != nil {
			return fmt.Errorf("%s refresh cache error: %w", name, err)
		}
		return nil
	}

	if err := runStep("setting", settingRefreshCache); err != nil {
		return err
	}
	if err := runStep("channel", channelRefreshCache); err != nil {
		return err
	}
	if err := runStep("channel group", channelGroupRefreshCache); err != nil {
		return err
	}
	if err := runStep("group", groupRefreshCache); err != nil {
		return err
	}
	if err := runStep("api key", apiKeyRefreshCache); err != nil {
		return err
	}
	if err := runStep("llm", llmRefreshCache); err != nil {
		return err
	}
	if err := runStep("model auto-add rule", autoAddRuleRefreshCache); err != nil {
		return err
	}
	if err := runStep("model capability", capabilityRefreshCache); err != nil {
		return err
	}
	if err := runStep("model task capability", taskCapabilityRefreshCache); err != nil {
		return err
	}
	if err := runStep("model reference", modelReferenceRefreshCache); err != nil {
		return err
	}
	if err := runStep("stats", statsRefreshCache); err != nil {
		return err
	}
	if err := runStep("channel key usage", channelKeyUsageRefreshCache); err != nil {
		return err
	}
	if err := runStep("guard rules", guardRefreshCache); err != nil {
		return err
	}

	log.Infof("cache init complete in %s", time.Since(started).Round(time.Millisecond))

	// 注入质量权重读取函数（供 model.QualityGradeOf 跨包读取设置）。
	model.QualityWeightGetter = SettingGetIntDefault
	// 注入 Gemini OAuth 设置读取函数(供 model.geminiOAuthClientID/Secret 读取设置库)。
	// 读取失败/为空时 model 层会回退到环境变量与内置默认值。
	model.GeminiOAuthSettingGetter = SettingGetString

	return nil
}

func SaveCache() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := StatsSaveDB(ctx); err != nil {
		return err
	}
	return nil
}

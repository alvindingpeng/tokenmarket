package op

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/pluginhost"
	"github.com/charmbracelet/log"
	"github.com/dlclark/regexp2"
	"gorm.io/gorm/clause"
)

var (
	pluginMu           sync.Mutex
	pluginDir          string
	pluginHTTPFactory  func() (*http.Client, error)
	pluginAllowLocalFS bool
)

// PluginInstalledView is the API representation of an installed Magpie plugin.
type PluginInstalledView struct {
	model.InstalledPlugin
	Providers []string                      `json:"providers"`
	Options   map[string]any                `json:"options"`
	Details   []pluginhost.ProviderDescriptor `json:"provider_details,omitempty"`
}

// PluginMarketView combines market catalog metadata with local install state.
type PluginMarketView struct {
	pluginhost.MarketListing
	Installed     bool   `json:"installed"`
	InstalledID   int    `json:"installed_id,omitempty"`
	Enabled       bool   `json:"enabled"`
	LoadedVersion string `json:"loaded_version,omitempty"`
	LoadError     string `json:"load_error,omitempty"`
}

// InitPluginHost configures plugin storage and loads enabled plugins into the Bun host process.
func InitPluginHost(ctx context.Context, dataDir string, httpFactory func() (*http.Client, error)) error {
	pluginMu.Lock()
	pluginDir = absPluginPath(filepath.Join(dataDir, "plugins_data"))
	pluginHTTPFactory = httpFactory
	pluginMu.Unlock()

	host := pluginhost.Default()
	host.SetBaseDir(pluginDir)
	host.OnAuthUpdated = persistPluginAuthUpdate
	if httpFactory != nil {
		host.HTTPClientFunc = httpFactory
	}

	return reloadAllInstalledPlugins(ctx)
}

// absPluginPath resolves a possibly relative plugin path (dataDir is often "data" relative to
// the service WorkingDirectory) to an absolute one; the JS host runs with a different cwd.
func absPluginPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func currentPluginBaseDir() string {
	pluginMu.Lock()
	defer pluginMu.Unlock()
	if pluginDir != "" {
		return absPluginPath(pluginDir)
	}
	return absPluginPath(filepath.Join(os.TempDir(), "switchyard-plugins-data"))
}

func currentPluginHTTPClient() *http.Client {
	pluginMu.Lock()
	f := pluginHTTPFactory
	pluginMu.Unlock()
	if f != nil {
		if cl, err := f(); err == nil && cl != nil {
			return cl
		}
	}
	if ProbeClientFactory != nil {
		if cl, err := ProbeClientFactory(model.ChannelConfig{Proxy: true}); err == nil && cl != nil {
			return cl
		}
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func pluginHost() *pluginhost.Host {
	h := pluginhost.Default()
	if h.BaseDir() == "" {
		h.SetBaseDir(currentPluginBaseDir())
	}
	if h.OnAuthUpdated == nil {
		h.OnAuthUpdated = persistPluginAuthUpdate
	}
	return h
}

func persistPluginAuthUpdate(provider, accountKey string, auth map[string]any) {
	if !strings.HasPrefix(accountKey, "ck:") || len(auth) == 0 {
		return
	}
	keyID, err := strconv.Atoi(strings.TrimPrefix(accountKey, "ck:"))
	if err != nil || keyID <= 0 {
		return
	}
	current, ok := channelKeyCache.Get(keyID)
	if !ok {
		return
	}
	rawBytes, err := json.Marshal(auth)
	if err != nil {
		return
	}
	rawJSON := string(rawBytes)
	if rawJSON == current.Key {
		return
	}
	now := time.Now()
	identity := model.ChannelKey{
		ID:               current.ID,
		ChannelID:        current.ChannelID,
		ChannelKeyConfig: model.ChannelKeyConfig{Name: current.Name},
	}
	conn := db.GetDB()
	if conn != nil {
		if err := conn.Model(&identity).Where("id = ?", current.ID).Updates(map[string]any{
			"key":              rawJSON,
			"token_refresh_at": &now,
		}).Error; err != nil {
			log.Warnf("plugin auth update persist key=%d (%s): %v", keyID, provider, err)
			return
		}
	}
	updateChannelKeyBreakerCache(keyID, func(cached *model.ChannelKey) {
		cached.Key = rawJSON
		cached.TokenRefreshAt = &now
	})
}

func reloadAllInstalledPlugins(ctx context.Context) error {
	conn := db.GetDB()
	if conn == nil {
		return nil
	}
	var rows []model.InstalledPlugin
	if err := conn.WithContext(ctx).Order("id ASC").Find(&rows).Error; err != nil {
		return err
	}
	specs := make([]pluginhost.PluginSpec, 0, len(rows))
	for _, r := range rows {
		if !r.Enabled || strings.TrimSpace(r.InstallDir) == "" {
			continue
		}
		var opts map[string]any
		if strings.TrimSpace(r.OptionsJSON) != "" {
			_ = json.Unmarshal([]byte(r.OptionsJSON), &opts)
		}
		specs = append(specs, pluginhost.PluginSpec{
			Package: r.Package,
			Dir:     absPluginPath(r.InstallDir),
			Options: opts,
		})
	}
	host := pluginHost()
	if len(specs) == 0 {
		// Still reset provider map cleanly if all plugins were disabled/removed.
		if host.RuntimeStatus().Running {
			_, _, _ = host.Reload(ctx, nil)
		}
		return nil
	}
	statuses, providers, err := host.Reload(ctx, specs)
	if err != nil {
		return err
	}

	errByPkg := make(map[string]string, len(statuses))
	for _, st := range statuses {
		errByPkg[st.Package] = st.Error
	}
	provByPkg := make(map[string][]string)
	for _, p := range providers {
		provByPkg[p.Package] = append(provByPkg[p.Package], p.ID)
	}
	for _, r := range rows {
		loadErr := ""
		provJSON := r.ProvidersJSON
		if r.Enabled {
			loadErr = errByPkg[r.Package]
			if ids := provByPkg[r.Package]; len(ids) > 0 {
				sort.Strings(ids)
				if b, mErr := json.Marshal(ids); mErr == nil {
					provJSON = string(b)
				}
			}
		}
		resolvedDir := absPluginPath(r.InstallDir)
		if loadErr != r.LoadError || provJSON != r.ProvidersJSON || resolvedDir != r.InstallDir {
			_ = conn.WithContext(ctx).Model(&model.InstalledPlugin{}).Where("id = ?", r.ID).Updates(map[string]any{
				"install_dir":    resolvedDir,
				"load_error":     loadErr,
				"providers_json": provJSON,
				"updated_at":     time.Now(),
			}).Error
		}
	}
	return nil
}

// PluginRuntimeStatus returns Bun/Node host availability and running state.
func PluginRuntimeStatus() pluginhost.RuntimeStatus {
	return pluginHost().RuntimeStatus()
}

// PluginMarketList returns the Magpie provider plugin catalog annotated with installation state.
func PluginMarketList(ctx context.Context, forceRefresh bool) ([]PluginMarketView, string, error) {
	items, source := pluginhost.FetchMarket(ctx, currentPluginHTTPClient(), forceRefresh)
	installed, err := PluginInstalledList(ctx)
	if err != nil {
		installed = nil
	}
	byPkg := make(map[string]PluginInstalledView, len(installed))
	for _, ins := range installed {
		byPkg[ins.Package] = ins
	}
	out := make([]PluginMarketView, 0, len(items))
	for _, item := range items {
		ins, installed := byPkg[item.Package]
		if item.CloudSupport == pluginhost.CloudSupportDesktopOnly && !installed {
			continue
		}
		v := PluginMarketView{MarketListing: item}
		if installed {
			v.Installed = true
			v.InstalledID = ins.ID
			v.Enabled = ins.Enabled
			v.LoadedVersion = ins.Version
			v.LoadError = ins.LoadError
		}
		out = append(out, v)
	}
	return out, source, nil
}

// PluginInstalledList lists all locally installed Magpie plugins with loaded provider descriptors.
func PluginInstalledList(ctx context.Context) ([]PluginInstalledView, error) {
	conn := db.GetDB()
	if conn == nil {
		return nil, nil
	}
	var rows []model.InstalledPlugin
	if err := conn.WithContext(ctx).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	allProviders := pluginHost().Providers()
	byPkg := make(map[string][]pluginhost.ProviderDescriptor)
	for _, p := range allProviders {
		byPkg[p.Package] = append(byPkg[p.Package], p)
	}
	out := make([]PluginInstalledView, 0, len(rows))
	for _, r := range rows {
		var provs []string
		_ = json.Unmarshal([]byte(r.ProvidersJSON), &provs)
		var opts map[string]any
		_ = json.Unmarshal([]byte(r.OptionsJSON), &opts)
		if provs == nil {
			provs = []string{}
		}
		if opts == nil {
			opts = map[string]any{}
		}
		out = append(out, PluginInstalledView{
			InstalledPlugin: r,
			Providers:       provs,
			Options:         opts,
			Details:         byPkg[r.Package],
		})
	}
	return out, nil
}

// PluginProvidersList returns all active provider descriptors loaded by enabled plugins.
func PluginProvidersList() []pluginhost.ProviderDescriptor {
	list := pluginHost().Providers()
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// PluginProviderOf looks up a single loaded provider descriptor by provider ID.
func PluginProviderOf(providerID string) (pluginhost.ProviderDescriptor, bool) {
	return pluginHost().ProviderOf(providerID)
}

// PluginChannelBrief summarizes an existing DialectPlugin channel bound to a provider.
type PluginChannelBrief struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	KeyCount int    `json:"key_count"`
}

// PluginEnsureChannelResult is returned when locating or auto-creating a plugin provider's backing channel.
type PluginEnsureChannelResult struct {
	ProviderID  string               `json:"provider_id"`
	ChannelID   int                  `json:"channel_id"`
	ChannelName string               `json:"channel_name"`
	Created     bool                 `json:"created"`
	Channels    []PluginChannelBrief `json:"channels"`
}

// PluginEnsureChannel locates existing DialectPlugin channels for providerID accessible to scope,
// or creates a clean default plugin channel if none exists yet so accounts can be signed in directly
// from the Plugin Management UI before visiting Channel Management.
func PluginEnsureChannel(ctx context.Context, scope model.Scope, providerID string) (*PluginEnsureChannelResult, error) {
	conn := db.GetDB()
	if conn == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		return nil, fmt.Errorf("provider_id is required")
	}
	desc, ok := PluginProviderOf(pid)
	if !ok {
		return nil, fmt.Errorf("插件供应商 %q 未加载或未启用", pid)
	}

	q := conn.WithContext(ctx).Model(&model.Channel{}).
		Where("dialect = ? AND sub_platform = ?", model.DialectPlugin, pid)
	if scope.Role != model.RoleAdmin {
		q = q.Where("user_id = ?", scope.ID)
	}
	var rows []model.Channel
	if err := q.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}

	created := false
	if len(rows) == 0 {
		baseName := strings.TrimSpace(desc.Name)
		if baseName == "" {
			baseName = pid
		}
		rotation := "roundrobin"
		if desc.HasUsage {
			rotation = model.KeyRotationQuotaBalance
		}
		detail := &model.ChannelDetail{
			ChannelConfig: model.ChannelConfig{
				Name:                baseName,
				Enabled:             true,
				BaseURL:             "",
				Dialect:             model.DialectPlugin,
				SubPlatform:         pid,
				KeyRotationStrategy: rotation,
				ModelAutoAdd:        true,
			},
		}
		ch, err := ChannelCreate(detail, scope, ctx)
		if err != nil {
			// Handle channel name collision gracefully by appending suffix.
			detail.Name = baseName + " (Plugin)"
			ch, err = ChannelCreate(detail, scope, ctx)
			if err != nil {
				return nil, fmt.Errorf("auto-create plugin channel: %w", err)
			}
		}
		rows = []model.Channel{{ID: ch.ID, ChannelConfig: ch.ChannelConfig}}
		created = true
	}

	briefs := make([]PluginChannelBrief, 0, len(rows))
	for _, r := range rows {
		briefs = append(briefs, PluginChannelBrief{
			ID:       r.ID,
			Name:     r.Name,
			Enabled:  r.Enabled,
			KeyCount: len(ChannelKeysByChannel(r.ID)),
		})
	}
	return &PluginEnsureChannelResult{
		ProviderID:  pid,
		ChannelID:   briefs[0].ID,
		ChannelName: briefs[0].Name,
		Created:     created,
		Channels:    briefs,
	}, nil
}

// PluginInstall installs or upgrades a Magpie provider plugin package and reloads the plugin host.
func PluginInstall(ctx context.Context, spec string) (*PluginInstalledView, error) {
	conn := db.GetDB()
	if conn == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if pluginhost.IsDesktopOnlyPackage(spec) {
		return nil, fmt.Errorf("该插件仅支持桌面端运行，当前服务端架构不支持桌面端插件")
	}
	pluginMu.Lock()
	allowLocal := pluginAllowLocalFS
	pluginMu.Unlock()

	meta, err := pluginhost.InstallPackage(ctx, currentPluginHTTPClient(), currentPluginBaseDir(), spec, allowLocal)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	row := model.InstalledPlugin{
		Package:       meta.Package,
		Name:          meta.Name,
		Version:       meta.Version,
		Icon:          meta.Icon,
		Source:        meta.Source,
		InstallDir:    meta.Dir,
		Enabled:       true,
		ProvidersJSON: "[]",
		OptionsJSON:   "{}",
		InstalledAt:   now,
		UpdatedAt:     now,
	}
	if err := conn.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "package"}},
		DoUpdates: clause.AssignmentColumns([]string{"name", "version", "icon", "source", "install_dir", "enabled", "load_error", "updated_at"}),
	}).Create(&row).Error; err != nil {
		return nil, fmt.Errorf("save installed plugin: %w", err)
	}

	if err := reloadAllInstalledPlugins(ctx); err != nil {
		return nil, fmt.Errorf("plugin installed cleanly, reload failed: %w", err)
	}
	views, err := PluginInstalledList(ctx)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		if v.Package == meta.Package {
			copied := v
			return &copied, nil
		}
	}
	return nil, fmt.Errorf("installed plugin %q not found after save", meta.Package)
}

// PluginToggle enables or disables an installed plugin and reloads active plugins.
func PluginToggle(ctx context.Context, id int, enabled bool) error {
	conn := db.GetDB()
	if conn == nil {
		return fmt.Errorf("database not initialized")
	}
	res := conn.WithContext(ctx).Model(&model.InstalledPlugin{}).Where("id = ?", id).Updates(map[string]any{
		"enabled":    enabled,
		"updated_at": time.Now(),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("plugin %d not found", id)
	}
	return reloadAllInstalledPlugins(ctx)
}

// PluginUpdateOptions updates per-plugin option switches and reloads the host.
func PluginUpdateOptions(ctx context.Context, id int, options map[string]any) error {
	conn := db.GetDB()
	if conn == nil {
		return fmt.Errorf("database not initialized")
	}
	raw, err := json.Marshal(options)
	if err != nil {
		return err
	}
	res := conn.WithContext(ctx).Model(&model.InstalledPlugin{}).Where("id = ?", id).Updates(map[string]any{
		"options_json": string(raw),
		"updated_at":   time.Now(),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("plugin %d not found", id)
	}
	return reloadAllInstalledPlugins(ctx)
}

// PluginUninstall removes an installed plugin record and directory and reloads active plugins.
func PluginUninstall(ctx context.Context, id int) error {
	conn := db.GetDB()
	if conn == nil {
		return fmt.Errorf("database not initialized")
	}
	var existing model.InstalledPlugin
	if err := conn.WithContext(ctx).First(&existing, id).Error; err != nil {
		return fmt.Errorf("plugin %d not found", id)
	}
	if err := conn.WithContext(ctx).Delete(&model.InstalledPlugin{}, id).Error; err != nil {
		return err
	}
	// Clean extracted slot directory only when inside our managed base directory.
	pluginsRoot := filepath.Join(currentPluginBaseDir(), "plugins")
	if existingDir := absPluginPath(existing.InstallDir); existingDir != "" {
		if rel, rErr := filepath.Rel(pluginsRoot, existingDir); rErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			slot := strings.Split(filepath.ToSlash(rel), "/")[0]
			if slot != "" && slot != "." && slot != ".." {
				_ = os.RemoveAll(filepath.Join(pluginsRoot, slot))
			}
		}
	}
	return reloadAllInstalledPlugins(ctx)
}

func channelProxyURL(cfg model.ChannelConfig) string {
	if !cfg.Proxy {
		return ""
	}
	if raw := strings.TrimSpace(cfg.ChannelProxy); raw != "" {
		return raw
	}
	globalProxy, _ := SettingGetString(model.SettingKeyProxyURL)
	return strings.TrimSpace(globalProxy)
}

func parseChannelKeyPluginAuth(k model.ChannelKey) map[string]any {
	raw := strings.TrimSpace(k.Key)
	if raw == "" {
		return map[string]any{}
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil && m != nil {
			return m
		}
	}
	return map[string]any{"type": "api", "key": raw}
}

func pluginAccountKey(k model.ChannelKey) string {
	if k.ID > 0 {
		return fmt.Sprintf("ck:%d", k.ID)
	}
	return "draft:" + k.Name
}

// PluginSignInResult describes the persisted credential created after finishing plugin auth.
type PluginSignInResult struct {
	ChannelKeyID int    `json:"channel_key_id"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
}

func saveSignedInPluginKey(ctx context.Context, channel model.Channel, keyName string, auth map[string]any, enabled bool, priority int) (*PluginSignInResult, error) {
	keyName = strings.TrimSpace(keyName)
	if keyName == "" {
		return nil, fmt.Errorf("credential name is required")
	}
	if len(keyName) > 64 {
		return nil, fmt.Errorf("credential name exceeds 64 chars")
	}
	rawBytes, err := json.Marshal(auth)
	if err != nil {
		return nil, fmt.Errorf("encode plugin credential: %w", err)
	}
	keyRow := model.ChannelKey{
		ChannelID: channel.ID,
		ChannelKeyConfig: model.ChannelKeyConfig{
			Name:            keyName,
			Key:             string(rawBytes),
			Enabled:         enabled,
			Priority:        priority,
			AccountPlatform: channel.SubPlatform,
		},
	}
	if err := db.GetDB().WithContext(ctx).Create(&keyRow).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("credential name %q already exists in this channel", keyName)
		}
		return nil, fmt.Errorf("save plugin credential: %w", err)
	}
	var stored model.ChannelKey
	if err := db.GetDB().WithContext(ctx).First(&stored, keyRow.ID).Error; err == nil {
		channelKeyCache.Set(stored.ID, stored)
	}
	inheritChannelGrantsForImportedKey(ctx, channel.ID, keyRow.ID)
	return &PluginSignInResult{
		ChannelKeyID: keyRow.ID,
		Name:         keyName,
		Provider:     channel.SubPlatform,
	}, nil
}

// PluginSignInBegin starts a plugin sign-in flow (returns immediately with key saved for API methods or session for OAuth/device code).
func PluginSignInBegin(ctx context.Context, scope model.Scope, channelID int, keyName string, methodIndex int, inputs map[string]any, enabled bool, priority int) (pluginhost.AuthorizeStartResult, *PluginSignInResult, error) {
	ch, err := ChannelGet(channelID)
	if err != nil || !scope.Owns(ch.UserID) {
		return pluginhost.AuthorizeStartResult{}, nil, fmt.Errorf("channel not found")
	}
	if ch.Dialect != model.DialectPlugin || strings.TrimSpace(ch.SubPlatform) == "" {
		return pluginhost.AuthorizeStartResult{}, nil, fmt.Errorf("channel %s is not a plugin channel", ch.Name)
	}
	res, err := pluginHost().AuthorizeStart(ctx, ch.SubPlatform, methodIndex, inputs, channelProxyURL(ch.ChannelConfig), "")
	if err != nil {
		return pluginhost.AuthorizeStartResult{}, nil, err
	}
	if res.Done && res.Auth != nil {
		saved, saveErr := saveSignedInPluginKey(ctx, ch, keyName, res.Auth, enabled, priority)
		if saveErr != nil {
			return pluginhost.AuthorizeStartResult{}, nil, saveErr
		}
		res.Auth = nil
		return res, saved, nil
	}
	return res, nil, nil
}

// PluginSignInComplete completes an in-flight OAuth/device-code plugin sign-in and saves the resulting key.
func PluginSignInComplete(ctx context.Context, scope model.Scope, channelID int, keyName, session, code string, enabled bool, priority int) (*PluginSignInResult, error) {
	ch, err := ChannelGet(channelID)
	if err != nil || !scope.Owns(ch.UserID) {
		return nil, fmt.Errorf("channel not found")
	}
	if ch.Dialect != model.DialectPlugin || strings.TrimSpace(ch.SubPlatform) == "" {
		return nil, fmt.Errorf("channel %s is not a plugin channel", ch.Name)
	}
	res, err := pluginHost().AuthorizeComplete(ctx, session, code)
	if err != nil {
		return nil, err
	}
	if !res.Done || res.Auth == nil {
		msg := strings.TrimSpace(res.Error)
		if msg == "" {
			msg = "plugin sign-in did not complete"
		}
		return nil, errors.New(msg)
	}
	return saveSignedInPluginKey(ctx, ch, keyName, res.Auth, enabled, priority)
}

// PluginCheckinKey invokes auth.checkin for a saved key on a plugin channel.
func PluginCheckinKey(ctx context.Context, scope model.Scope, channelID int, keyName string) ([]pluginhost.CheckinResult, error) {
	ch, err := ChannelGet(channelID)
	if err != nil || !scope.Owns(ch.UserID) {
		return nil, fmt.Errorf("channel not found")
	}
	if ch.Dialect != model.DialectPlugin || strings.TrimSpace(ch.SubPlatform) == "" {
		return nil, fmt.Errorf("channel %s is not a plugin channel", ch.Name)
	}
	keys := ChannelKeysByChannel(ch.ID)
	sort.Slice(keys, func(i, j int) bool { return keys[i].Name < keys[j].Name })
	var out []pluginhost.CheckinResult
	for _, k := range keys {
		if keyName != "" && k.Name != keyName {
			continue
		}
		res, cErr := pluginHost().Checkin(ctx, ch.SubPlatform, pluginAccountKey(k), parseChannelKeyPluginAuth(k), channelProxyURL(ch.ChannelConfig))
		if cErr != nil {
			res = pluginhost.CheckinResult{OK: false, Message: cErr.Error()}
		}
		out = append(out, res)
	}
	if keyName != "" && len(out) == 0 {
		return nil, fmt.Errorf("channel key %q not found", keyName)
	}
	return out, nil
}

// PluginDailyCheckinScheduledRun runs auth.checkin across enabled keys of enabled DialectPlugin channels whose provider supports check-in.
func PluginDailyCheckinScheduledRun(ctx context.Context) error {
	for _, ch := range channelCache.GetAll() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !ch.Enabled || ch.Dialect != model.DialectPlugin || strings.TrimSpace(ch.SubPlatform) == "" {
			continue
		}
		desc, ok := PluginProviderOf(ch.SubPlatform)
		if !ok || !desc.HasCheckin {
			continue
		}
		for _, k := range ChannelKeysByChannel(ch.ID) {
			if !k.Enabled {
				continue
			}
			res, err := pluginHost().Checkin(ctx, ch.SubPlatform, pluginAccountKey(k), parseChannelKeyPluginAuth(k), channelProxyURL(ch.ChannelConfig))
			if err != nil {
				log.Warnf("plugin checkin channel=%d (%s) key=%s: %v", ch.ID, ch.Name, k.Name, err)
			} else if res.Message != "" {
				log.Infof("plugin checkin channel=%d (%s) key=%s: ok=%v msg=%s", ch.ID, ch.Name, k.Name, res.OK, res.Message)
			}
		}
	}
	return nil
}

func probePluginChannelModels(ctx context.Context, target model.ChannelConfig, channelKey model.ChannelKey) ([]model.ChannelFetchModel, error) {
	providerID := strings.TrimSpace(target.SubPlatform)
	if providerID == "" {
		return nil, fmt.Errorf("plugin provider (sub_platform) is required")
	}
	discovered, err := pluginHost().Models(ctx, providerID, pluginAccountKey(channelKey), parseChannelKeyPluginAuth(channelKey), channelProxyURL(target))
	if err != nil {
		return nil, err
	}

	var re, reGlobal *regexp2.Regexp
	if target.MatchRegex != "" {
		if re, err = regexp2.Compile(target.MatchRegex, regexp2.ECMAScript); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrProbeInvalidFilter, err)
		}
	}
	globalFilter, _ := SettingGetString(model.SettingKeyModelFilter)
	if globalFilter != "" {
		if reGlobal, err = regexp2.Compile(globalFilter, regexp2.ECMAScript); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrProbeInvalidFilter, err)
		}
	}
	_ = regexp.MustCompile("")

	out := make([]model.ChannelFetchModel, 0, len(discovered))
	for _, m := range discovered {
		if re != nil {
			matched, mErr := re.MatchString(m.ID)
			if mErr != nil {
				return nil, mErr
			}
			if !matched {
				continue
			}
		}
		if reGlobal != nil {
			matched, mErr := reGlobal.MatchString(m.ID)
			if mErr != nil {
				return nil, mErr
			}
			if !matched {
				continue
			}
		}
		item := model.ChannelFetchModel{
			Name:      m.ID,
			Protocols: m.Protocols,
		}
		if capInfo, ok := CapabilityGet(m.ID); ok {
			item.Capability = capInfo.MediaKind()
			item.Source = model.CapabilitySourceModelsDev
		}
		out = append(out, item)
	}
	return out, nil
}

func probePluginKeyUsage(ctx context.Context, ch model.Channel, k model.ChannelKey) (balanceProbeResult, error) {
	res, err := pluginHost().Usage(ctx, ch.SubPlatform, pluginAccountKey(k), parseChannelKeyPluginAuth(k), channelProxyURL(ch.ChannelConfig))
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized") || strings.Contains(msg, "invalid_grant") || strings.Contains(msg, "expired") {
			raisePluginAccountAlert(ch.ID, k.Name, ch.SubPlatform, "plugin_auth_failed", err.Error())
		}
		return balanceProbeResult{}, err
	}
	if res.Error != "" {
		msg := strings.ToLower(res.Error)
		if strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized") || strings.Contains(msg, "invalid_grant") || strings.Contains(msg, "expired") {
			raisePluginAccountAlert(ch.ID, k.Name, ch.SubPlatform, "plugin_auth_failed", res.Error)
		}
		return balanceProbeResult{}, errors.New(res.Error)
	}
	rem := res.Remaining
	if res.Exhausted {
		rem = 0
		raisePluginAccountAlert(ch.ID, k.Name, ch.SubPlatform, "plugin_quota_exhausted", fmt.Sprintf("plugin account %s quota exhausted", k.Name))
	} else if res.Limit != nil && *res.Limit > 0 && rem / *res.Limit < 0.1 {
		raisePluginAccountAlert(ch.ID, k.Name, ch.SubPlatform, "plugin_quota_low", fmt.Sprintf("plugin account %s quota below 10%% (%.2f / %.2f)", k.Name, rem, *res.Limit))
	}
	cur := strings.TrimSpace(res.Currency)
	if cur == "" {
		cur = "CREDITS"
	}
	return balanceProbeResult{
		Remaining: rem,
		Limit:     res.Limit,
		Used:      res.Used,
		Currency:  cur,
		ResetAt:   res.ResetAt,
		Detail:    res.Detail,
	}, nil
}

func resolveEffectivePluginProxy(cfg model.ChannelConfig, egress model.ChannelEgress) string {
	if egress.ID != 0 {
		if egress.Kind == model.EgressKindDirect {
			return ""
		}
		return strings.TrimSpace(egress.URL)
	}
	return channelProxyURL(cfg)
}

// PreparePluginRelayRequest resolves baseURL, auth headers, and custom fetch requirement for a plugin relay round.
func PreparePluginRelayRequest(ctx context.Context, ch model.Channel, egress model.ChannelEgress, k model.ChannelKey, modelName, npm string, headers map[string]string) (pluginhost.PreparedRequest, error) {
	return pluginHost().PrepareRequest(ctx, ch.SubPlatform, pluginAccountKey(k), parseChannelKeyPluginAuth(k), resolveEffectivePluginProxy(ch.ChannelConfig, egress), modelName, npm, headers)
}

// PluginHostWatchdog checks whether enabled Magpie plugins have a live Bun/Node host
// subprocess and restarts it cleanly if it has exited unexpectedly.
func PluginHostWatchdog(ctx context.Context) error {
	conn := db.GetDB()
	if conn == nil {
		return nil
	}
	var enabledCount int64
	if err := conn.WithContext(ctx).Model(&model.InstalledPlugin{}).Where("enabled = ?", true).Count(&enabledCount).Error; err != nil {
		return err
	}
	if enabledCount == 0 {
		return nil
	}
	st := PluginRuntimeStatus()
	if !st.Available || st.Running {
		return nil
	}
	log.Warnf("plugin host watchdog: %d enabled plugins but host is down, restarting...", enabledCount)
	return reloadAllInstalledPlugins(ctx)
}

// ExecutePluginRelayFetch delegates an HTTP call through the plugin's custom loader.fetch.
func ExecutePluginRelayFetch(ctx context.Context, ch model.Channel, egress model.ChannelEgress, k model.ChannelKey, modelName, npm, method, url string, headers map[string]string, body []byte) (*http.Response, error) {
	return pluginHost().FetchRoundTrip(ctx, pluginhost.FetchParams{
		Provider:   ch.SubPlatform,
		AccountKey: pluginAccountKey(k),
		Auth:       parseChannelKeyPluginAuth(k),
		Proxy:      resolveEffectivePluginProxy(ch.ChannelConfig, egress),
		Method:     method,
		URL:        url,
		Headers:    headers,
		Body:       body,
	})
}

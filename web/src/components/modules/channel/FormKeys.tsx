import { useState } from 'react';
import { Plus, Trash2, Pencil, Check, RefreshCw, ShieldCheck, Activity, RotateCcw, CalendarCheck } from 'lucide-react';
import { toast } from 'sonner';
import { useTranslations } from 'use-intl';
import {
    useChannelQuotaStatus,
    useProbeChannelBalance,
    type ChannelKeyQuotaStatus,
    type QuotaUnit,
    type QuotaWindow,
} from '@/api/channel';
import { usePluginCheckin, usePluginProviders } from '@/api/plugin';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { IconButton } from '@/components/common/IconButton';
import { modelProbeRequest, useModelProbe } from './probe';
import { grantKey, inheritChannelGrantsForNewKey, type ChannelFormState } from './state';
import { AccountImport } from './AccountImport';
import { AccountImportBatch } from './AccountImportBatch';
import { AccountIdentity, AccountStateBadge } from './AccountBadge';
import { PluginSignInDialog } from './PluginSignInDialog';

// maskKey 显示凭据尾部, 其余以点替代; 过短的秘密连首尾都遮不住, 整条掩掉。
function maskKey(key: string) {
    return key.length <= 8 ? '••••••••' : `${key.slice(0, 3)}••••${key.slice(-4)}`;
}

function isMaskedSecret(v?: string) {
    return Boolean(v && v.includes('••••'));
}

function formatProbedSummary(live: ChannelKeyQuotaStatus) {
    if (live.probed_balance === undefined || live.probed_balance === null) return '';
    if (live.probed_currency === 'CREDITS') {
        if (live.probed_limit && live.probed_limit > 0) {
            return `${Math.round(live.probed_balance)} / ${Math.round(live.probed_limit)} cr (${Math.round(live.remaining_ratio * 100)}%)`;
        }
        return `${Math.round(live.probed_balance)} cr`;
    }
    const cur = live.probed_currency && live.probed_currency !== 'USD' ? `${live.probed_currency} ` : '$';
    return `${cur}${live.probed_balance.toFixed(2)}`;
}

// KeyDraft 是正在编辑的那一份凭据草稿; 讯飞三项对通用渠道恒为空, 填不填都不影响提交。
type KeyDraft = { name: string; key: string; app_id: string; api_secret: string; domain: string };

const emptyDraft: KeyDraft = { name: '', key: '', app_id: '', api_secret: '', domain: '' };

function formatQuotaValue(value: number, unit?: string) {
    if (!Number.isFinite(value)) return '0';
    if (unit === 'requests') return String(Math.round(value));
    if (unit === 'tokens') return value >= 1_000_000 ? `${(value / 1_000_000).toFixed(2)}M` : value >= 1000 ? `${(value / 1000).toFixed(1)}k` : String(Math.round(value));
    return `$${value.toFixed(2)}`;
}

function formatResetCountdown(resetAt?: string | null) {
    if (!resetAt) return '';
    const diffMs = new Date(resetAt).getTime() - Date.now();
    if (!Number.isFinite(diffMs) || diffMs <= 0) return '';
    const mins = Math.ceil(diffMs / 60_000);
    if (mins < 60) return `${mins}m`;
    const hours = Math.floor(mins / 60);
    const remMins = mins % 60;
    return remMins > 0 ? `${hours}h${remMins}m` : `${hours}h`;
}

// FormKeys 渠道凭据的增删改、订阅额度护栏配置与上游余额探测。
// 凭据改名后其授权要跟着改名, 否则授权会指向已不存在的凭据; 删除凭据同时删掉它的全部授权。
export function FormKeys({ state, setState, channelId, onAccountImported }: {
    state: ChannelFormState;
    setState: (next: ChannelFormState) => void;
    // channelId 只在编辑已存在的渠道时有值。账号导入走独立接口(直接落库),
    // 而本组件管理的是尚未提交的表单草稿 —— 两者语义不同, 所以导入入口只在
    // 渠道已存在时给出: 新建渠道还没有凭据表可写, 此时导入必然失败。
    channelId?: number;
    // 导入成功后让父级重新拉渠道详情: 导入的凭据直接进了库, 不会出现在 state.keys 草稿里,
    // 不重拉的话使用者会以为导入没生效。
    onAccountImported?: () => void;
}) {
    const t = useTranslations('channel.form');
    const { probe, pendingKey } = useModelProbe();
    const { data: quotaStatuses } = useChannelQuotaStatus(channelId, channelId !== undefined && channelId > 0);
    const probeBalance = useProbeChannelBalance();
    const pluginProvidersQuery = usePluginProviders(state.dialect === 'plugin');
    const selectedPluginProvider = (pluginProvidersQuery.data ?? []).find((p) => p.id === state.sub_platform);
    const pluginCheckin = usePluginCheckin();
    // editing 用凭据名而不是下标定位: 名字是渠道内唯一标识, 删除其他行时不会错位到别的凭据上。
    const [editing, setEditing] = useState<string | null>(null);
    const [quotaOpenKey, setQuotaOpenKey] = useState<string | null>(null);
    const [draft, setDraft] = useState<KeyDraft>(emptyDraft);

    const statusByKeyName = new Map<string, ChannelKeyQuotaStatus>(
        (quotaStatuses ?? []).map((item) => [item.key_name, item]),
    );
    const canProbeBalance = channelId !== undefined && channelId > 0 && (
        state.balance_probe_preset !== '' || (state.dialect === 'plugin' && Boolean(selectedPluginProvider?.has_usage))
    );

    const runBalanceProbe = (keyName?: string) => {
        if (!canProbeBalance || !channelId) return;
        probeBalance.mutate(
            { id: channelId, key_name: keyName },
            {
                onSuccess: () => toast.success(t('quotaProbeSuccess')),
                onError: (err) => toast.error(err.message),
            },
        );
    };

    const updateKeyField = (keyName: string, patch: Partial<ChannelFormState['keys'][number]>) => {
        setState({
            ...state,
            keys: state.keys.map((k) => (k.name === keyName ? { ...k, ...patch } : k)),
        });
    };

    const renameGrants = (from: string, to: string) => {
        const grants = new Map(state.grants);
        for (const modelName of state.models) {
            const old = grantKey(modelName, from);
            const grant = grants.get(old);
            if (grant === undefined) continue;
            grants.delete(old);
            grants.set(grantKey(modelName, to), grant);
        }
        return grants;
    };

    const commit = (current: string) => {
        const name = draft.name.trim();
        if (!name || state.keys.some((k) => k.name === name && k.name !== current)) return;
        setState({
            ...state,
            // 两个秘密留空表示不改: 输入框是掩码态, 用户常只改名称或只换其中一个秘密, 空着提交会把旧值冲掉。
            keys: state.keys.map((k) => (k.name === current ? {
                ...k,
                name,
                key: draft.key.trim() || k.key,
                app_id: draft.app_id.trim() || k.app_id,
                api_secret: draft.api_secret.trim() || k.api_secret,
                domain: draft.domain.trim(),
            } : k)),
            grants: name === current ? state.grants : renameGrants(current, name),
        });
        setEditing(null);
        if (quotaOpenKey === current) {
            setQuotaOpenKey(name);
        }
    };

    const remove = (name: string) => {
        const grants = new Map(state.grants);
        for (const modelName of state.models) grants.delete(grantKey(modelName, name));
        setState({ ...state, keys: state.keys.filter((k) => k.name !== name), grants });
        // 删掉的正好是正在编辑的那一行时退出编辑态, 否则保留原编辑目标。
        setEditing((current) => (current === name ? null : current));
        setQuotaOpenKey((current) => (current === name ? null : current));
    };

    const grantCount = (keyName: string) =>
        state.models.filter((m) => (state.grants.get(grantKey(m, keyName)) ?? 0) !== 0).length;

    const add = () => {
        // 名称在渠道内唯一, 递增取一个未占用的默认名；自动继承当前渠道已有模型授权，直接加入轮询池。
        let n = state.keys.length + 1;
        while (state.keys.some((k) => k.name === `key-${n}`)) n += 1;
        const newName = `key-${n}`;
        const grants = inheritChannelGrantsForNewKey(state.models, state.keys, state.grants, newName);
        setState({
            ...state,
            keys: [
                ...state.keys,
                {
                    ...emptyDraft,
                    name: newName,
                    enabled: true,
                    priority: 0,
                    quota_unit: 'usd',
                    quota_window: '5h',
                    quota_limit: 0,
                    quota_guard_percent: 95,
                    quota_used_offset: 0,
                    quota_anchor_at: null,
                    quota_strict: true,
                    quota_secondary_window: '',
                    quota_secondary_limit: 0,
                    quota_secondary_used_offset: 0,
                    probe_token: '',
                    probe_account_id: '',
                },
            ],
            grants,
        });
        setDraft({ ...emptyDraft, name: newName });
        setEditing(newName);
    };

    const renderKeyQuotaBadge = (channelKey: ChannelFormState['keys'][number]) => {
        const live = statusByKeyName.get(channelKey.savedName ?? channelKey.name);
        const hasProbed = live?.probed_balance !== undefined && live?.probed_balance !== null && !live?.probed_error;
        const hasConfiguredLocal = (channelKey.quota_limit ?? 0) > 0 || (channelKey.quota_secondary_limit ?? 0) > 0;
        if (!live?.configured && !hasConfiguredLocal && !live?.probed_error) {
            return null;
        }
        const badgeClass = live?.exhausted
            ? 'bg-destructive/15 text-destructive border-destructive/30'
            : live?.guard_reached
                ? 'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30'
                : 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border-emerald-500/25';

        if (live?.probed_error && !hasConfiguredLocal) {
            return (
                <span className="inline-flex items-center rounded-md border border-destructive/30 bg-destructive/10 px-1.5 py-0.5 text-[11px] text-destructive truncate max-w-28" title={live.probed_error}>
                    {t('quotaProbeFailed')}
                </span>
            );
        }
        if (hasProbed && live?.probed_balance !== undefined && live.probed_balance !== null) {
            const label = live.probed_currency === 'CREDITS' && live.probed_limit && live.probed_limit > 0
                ? `${Math.round(live.remaining_ratio * 100)}%`
                : formatProbedSummary(live);
            const tip = live.probed_detail || formatProbedSummary(live);
            return (
                <span className={`inline-flex items-center rounded-md border px-1.5 py-0.5 text-[11px] tabular-nums ${badgeClass}`} title={tip}>
                    {label}
                </span>
            );
        }
        if (live?.primary) {
            const pctLeft = Math.round(live.remaining_ratio * 100);
            return (
                <span className={`inline-flex items-center rounded-md border px-1.5 py-0.5 text-[11px] tabular-nums ${badgeClass}`}>
                    {live.exhausted ? t('quotaGuardExhaustedBadge') : `${pctLeft}%`}
                </span>
            );
        }
        if (hasConfiguredLocal) {
            return (
                <span className="inline-flex items-center rounded-md border border-border bg-muted/50 px-1.5 py-0.5 text-[11px] text-muted-foreground tabular-nums">
                    {formatQuotaValue(channelKey.quota_limit ?? 0, channelKey.quota_unit)}/{channelKey.quota_window || 'total'}
                </span>
            );
        }
        return null;
    };

    return (
        // 撑满步骤区高度, 凭据列表内部滚动。
        <div className="flex flex-col gap-3 h-full min-h-0">
            <div className="flex items-center justify-between shrink-0">
                <span className="text-sm font-medium">{t('keys')} ({state.keys.length})</span>
                <div className="flex items-center gap-1">
                    {canProbeBalance && (
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={probeBalance.isPending}
                            onClick={() => runBalanceProbe()}
                            className="h-8 rounded-lg px-2.5 text-xs gap-1.5"
                        >
                            <Activity className={`size-3.5 ${probeBalance.isPending ? 'animate-pulse' : ''}`} />
                            {t('quotaProbeAll')}
                        </Button>
                    )}
                    {/* 导入账号只在编辑已存在的渠道时出现: 新建渠道还没有可写的凭据表。 */}
                    {channelId !== undefined && state.dialect === 'plugin' && state.sub_platform && (
                        <PluginSignInDialog
                            channelId={channelId}
                            providerId={state.sub_platform}
                            existingKeyNames={state.keys.map((k) => k.name)}
                            onImported={onAccountImported}
                        />
                    )}
                    {channelId !== undefined && state.dialect !== 'plugin' && (
                        <div className="flex items-center gap-1">
                            {/* 方言一并传下去: 导入弹层据此在选平台时就拦住"这个渠道不收这个平台"的错误,
                                而不是让它在转发期以 403 + 30 分钟熔断的形式发作。 */}
                            <AccountImport channelId={channelId} dialect={state.dialect} onImported={onAccountImported} />
                            <AccountImportBatch channelId={channelId} dialect={state.dialect} onImported={onAccountImported} />
                        </div>
                    )}
                    <IconButton onClick={add} className="size-9" tip={t('keyAdd')}>
                        <Plus className="size-4" />
                    </IconButton>
                </div>
            </div>

            <div className="flex-1 min-h-0 overflow-y-auto overscroll-contain space-y-2">
                {state.keys.map((channelKey) => editing === channelKey.name ? (
                    <div key={channelKey.name} className="rounded-xl border border-border p-2 space-y-2">
                        <div className="flex items-center gap-2">
                            <Input
                                value={draft.name}
                                onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                                placeholder={t('keyName')}
                                className="rounded-lg h-9 w-32"
                            />
                            {/* 秘密一律走掩码输入: 明文出现在屏幕上就会被肩窥或截屏带走。 */}
                            <Input
                                type="password"
                                autoComplete="off"
                                value={draft.key}
                                onChange={(e) => setDraft({ ...draft, key: e.target.value })}
                                placeholder={channelKey.key ? t('keySecretKeep') : state.dialect === 'xunfei' ? t('keyXunfei') : t('apiKey')}
                                className="rounded-lg h-9 flex-1"
                            />
                            <IconButton
                                onClick={() => commit(channelKey.name)}
                                disabled={!draft.name.trim()}
                                className="size-9"
                                tip={t('save')}
                            >
                                <Check className="size-4" />
                            </IconButton>
                        </div>
                        {/* 讯飞星火的凭据另要三项, 摆在第二行; 其他渠道不显示, 免得让人以为每个渠道都得填。 */}
                        {state.dialect === 'xunfei' && (
                            <div className="flex items-center gap-2">
                                <Input
                                    value={draft.app_id}
                                    onChange={(e) => setDraft({ ...draft, app_id: e.target.value })}
                                    placeholder={t('keyAppId')}
                                    className="rounded-lg h-9 w-32"
                                />
                                <Input
                                    type="password"
                                    autoComplete="off"
                                    value={draft.api_secret}
                                    onChange={(e) => setDraft({ ...draft, api_secret: e.target.value })}
                                    placeholder={channelKey.api_secret ? t('keySecretKeep') : t('keyApiSecret')}
                                    className="rounded-lg h-9 flex-1"
                                />
                                <Input
                                    value={draft.domain}
                                    onChange={(e) => setDraft({ ...draft, domain: e.target.value })}
                                    placeholder={t('keyDomain')}
                                    className="rounded-lg h-9 w-32"
                                />
                                {/* 与保存按钮同宽, 让两行的输入框左右对齐。 */}
                                <span className="size-9 shrink-0" />
                            </div>
                        )}
                    </div>
                ) : (
                    <div key={channelKey.name} className="rounded-xl border border-border overflow-hidden">
                        <div className="flex items-center gap-2.5 px-3 py-2">
                            <span className="text-sm font-medium truncate w-28">{channelKey.name}</span>
                            {/* 讯飞凭据多两个可读标识, 秘密则一律只露掩码。 */}
                            {state.dialect === 'xunfei' && (
                                <>
                                    <span className="text-xs font-mono text-muted-foreground truncate w-20">
                                        {channelKey.app_id || t('keyEmpty')}
                                    </span>
                                    <span className="text-xs font-mono text-muted-foreground truncate w-24">
                                        {channelKey.domain || t('keyEmpty')}
                                    </span>
                                </>
                            )}
                            {channelKey.account_kind ? (
                                <>
                                    <span className="flex-1 min-w-0"><AccountIdentity channelKey={channelKey} /></span>
                                    <AccountStateBadge channelKey={channelKey} />
                                </>
                            ) : (
                                <span className="text-xs font-mono text-muted-foreground flex-1 truncate">
                                    {channelKey.key ? maskKey(channelKey.key) : t('keyEmpty')}
                                    {state.dialect === 'xunfei' && ` / ${channelKey.api_secret ? maskKey(channelKey.api_secret) : t('keyEmpty')}`}
                                </span>
                            )}
                            {renderKeyQuotaBadge(channelKey)}
                            {/* 只显示该凭据自己的授权数, 模型集合是渠道级共享的, 总数对每条凭据都一样, 摆出来会被误读成它已获取的模型数。 */}
                            <span className="text-xs text-muted-foreground tabular-nums">
                                {grantCount(channelKey.name)}
                            </span>
                            <Switch
                                checked={channelKey.enabled}
                                onCheckedChange={(checked) => updateKeyField(channelKey.name, { enabled: checked })}
                            />
                            <IconButton
                                onClick={() => setQuotaOpenKey((cur) => (cur === channelKey.name ? null : channelKey.name))}
                                className={`size-8 ${quotaOpenKey === channelKey.name || (channelKey.quota_limit ?? 0) > 0 ? 'text-primary' : ''}`}
                                tip={t('quotaGuardTitle')}
                            >
                                <ShieldCheck className="size-4" />
                            </IconButton>
                            {canProbeBalance && (
                                <IconButton
                                    onClick={() => runBalanceProbe(channelKey.savedName ?? channelKey.name)}
                                    disabled={probeBalance.isPending}
                                    className="size-8"
                                    tip={t('quotaProbeOne')}
                                >
                                    <Activity className={`size-4 ${probeBalance.isPending ? 'animate-pulse' : ''}`} />
                                </IconButton>
                            )}
                            {channelId !== undefined && state.dialect === 'plugin' && selectedPluginProvider?.has_checkin && (
                                <IconButton
                                    onClick={() =>
                                        pluginCheckin.mutate(
                                            { channel_id: channelId, key_name: channelKey.savedName ?? channelKey.name },
                                            {
                                                onSuccess: (res) => {
                                                    const first = res[0];
                                                    if (first && !first.ok) toast.error(first.message || t('pluginCheckinDone'));
                                                    else toast.success(first?.message || t('pluginCheckinDone'));
                                                },
                                                onError: (e) => toast.error(e.message),
                                            },
                                        )
                                    }
                                    disabled={pluginCheckin.isPending}
                                    className="size-8"
                                    tip={t('pluginCheckinBtn')}
                                >
                                    <CalendarCheck className="size-4" />
                                </IconButton>
                            )}
                            {/* 逐条凭据探测: 各凭据在上游被授权的模型不同, 需按凭据分别取回。 */}
                            <IconButton
                                onClick={() => probe(state, setState, channelKey.name)}
                                disabled={pendingKey !== null || !modelProbeRequest(state, channelKey.name)}
                                className="size-8"
                                tip={t('modelRefresh')}
                            >
                                <RefreshCw className={`size-4 ${pendingKey === channelKey.name ? 'animate-spin' : ''}`} />
                            </IconButton>
                            <IconButton
                                onClick={() => {
                                    // 秘密不回填输入框: 编辑态只显示掩码, 留空提交即保持原值。
                                    setDraft({
                                        name: channelKey.name,
                                        key: '',
                                        app_id: channelKey.app_id,
                                        api_secret: '',
                                        domain: channelKey.domain,
                                    });
                                    setEditing(channelKey.name);
                                }}
                                className="size-8"
                                tip={t('edit')}
                            >
                                <Pencil className="size-4" />
                            </IconButton>
                            <IconButton
                                onClick={() => remove(channelKey.name)}
                                className="size-8 hover:text-destructive"
                                tip={t('delete')}
                            >
                                <Trash2 className="size-4" />
                            </IconButton>
                        </div>

                        {quotaOpenKey === channelKey.name && (() => {
                            const live = statusByKeyName.get(channelKey.savedName ?? channelKey.name);
                            const unit = channelKey.quota_unit || 'usd';
                            return (
                                <div className="border-t border-border bg-muted/25 px-3 py-2.5 space-y-2.5 text-xs">
                                    <div className="flex flex-wrap items-center justify-between gap-2">
                                        <span className="font-medium text-foreground">{t('quotaGuardTitle')}</span>
                                        <div className="flex items-center gap-3">
                                            <label className="flex items-center gap-1.5 cursor-pointer">
                                                <Switch
                                                    checked={channelKey.quota_strict ?? true}
                                                    onCheckedChange={(checked) => updateKeyField(channelKey.name, { quota_strict: checked })}
                                                />
                                                <span>{t('quotaStrict')}</span>
                                            </label>
                                            <Button
                                                type="button"
                                                variant="ghost"
                                                size="sm"
                                                onClick={() => updateKeyField(channelKey.name, {
                                                    quota_used_offset: 0,
                                                    quota_secondary_used_offset: 0,
                                                    quota_anchor_at: null,
                                                })}
                                                className="h-6 px-2 text-xs gap-1"
                                            >
                                                <RotateCcw className="size-3" />
                                                {t('quotaResetCalibration')}
                                            </Button>
                                        </div>
                                    </div>

                                    <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
                                        <div className="space-y-1">
                                            <Label className="text-[11px] text-muted-foreground">{t('quotaUnit')}</Label>
                                            <Select
                                                value={unit}
                                                onValueChange={(v) => updateKeyField(channelKey.name, { quota_unit: v as QuotaUnit })}
                                            >
                                                <SelectTrigger className="h-8 rounded-lg text-xs">
                                                    <SelectValue />
                                                </SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="usd">{t('quotaUnitUSD')}</SelectItem>
                                                    <SelectItem value="tokens">{t('quotaUnitTokens')}</SelectItem>
                                                    <SelectItem value="requests">{t('quotaUnitRequests')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="space-y-1">
                                            <Label className="text-[11px] text-muted-foreground">{t('quotaGuardPercent')}</Label>
                                            <Input
                                                type="number"
                                                min={1}
                                                max={100}
                                                value={channelKey.quota_guard_percent || 95}
                                                onChange={(e) => updateKeyField(channelKey.name, {
                                                    quota_guard_percent: Math.min(100, Math.max(1, Number(e.target.value) || 95)),
                                                })}
                                                className="h-8 rounded-lg text-xs"
                                            />
                                        </div>
                                        <div className="space-y-1">
                                            <Label className="text-[11px] text-muted-foreground">{t('quotaPriority')}</Label>
                                            <Input
                                                type="number"
                                                value={channelKey.priority ?? 0}
                                                onChange={(e) => updateKeyField(channelKey.name, { priority: Number(e.target.value) || 0 })}
                                                className="h-8 rounded-lg text-xs"
                                            />
                                        </div>
                                    </div>

                                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                                        <div className="space-y-1">
                                            <Label className="text-[11px] text-muted-foreground">{t('quotaPrimaryWindow')}</Label>
                                            <Select
                                                value={channelKey.quota_window || '5h'}
                                                onValueChange={(v) => updateKeyField(channelKey.name, { quota_window: v as QuotaWindow })}
                                            >
                                                <SelectTrigger className="h-8 rounded-lg text-xs">
                                                    <SelectValue />
                                                </SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="5h">{t('quotaWindow5H')}</SelectItem>
                                                    <SelectItem value="24h">{t('quotaWindow24H')}</SelectItem>
                                                    <SelectItem value="7d">{t('quotaWindow7D')}</SelectItem>
                                                    <SelectItem value="monthly">{t('quotaWindowMonthly')}</SelectItem>
                                                    <SelectItem value="total">{t('quotaWindowTotal')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="space-y-1">
                                            <Label className="text-[11px] text-muted-foreground">{t('quotaLimit')}</Label>
                                            <Input
                                                type="number"
                                                min={0}
                                                step="any"
                                                value={channelKey.quota_limit ?? 0}
                                                onChange={(e) => updateKeyField(channelKey.name, { quota_limit: Math.max(0, Number(e.target.value) || 0) })}
                                                placeholder="0"
                                                className="h-8 rounded-lg text-xs"
                                            />
                                        </div>
                                        <div className="space-y-1">
                                            <Label className="text-[11px] text-muted-foreground">{t('quotaUsedOffset')}</Label>
                                            <Input
                                                type="number"
                                                min={0}
                                                step="any"
                                                value={channelKey.quota_used_offset ?? 0}
                                                onChange={(e) => updateKeyField(channelKey.name, { quota_used_offset: Math.max(0, Number(e.target.value) || 0) })}
                                                placeholder="0"
                                                className="h-8 rounded-lg text-xs"
                                            />
                                        </div>
                                    </div>

                                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                                        <div className="space-y-1">
                                            <Label className="text-[11px] text-muted-foreground">{t('quotaSecondaryWindow')}</Label>
                                            <Select
                                                value={channelKey.quota_secondary_window || '__none__'}
                                                onValueChange={(v) => updateKeyField(channelKey.name, {
                                                    quota_secondary_window: (v === '__none__' ? '' : v) as QuotaWindow,
                                                })}
                                            >
                                                <SelectTrigger className="h-8 rounded-lg text-xs">
                                                    <SelectValue />
                                                </SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="__none__">{t('quotaWindowNone')}</SelectItem>
                                                    <SelectItem value="5h">{t('quotaWindow5H')}</SelectItem>
                                                    <SelectItem value="24h">{t('quotaWindow24H')}</SelectItem>
                                                    <SelectItem value="7d">{t('quotaWindow7D')}</SelectItem>
                                                    <SelectItem value="monthly">{t('quotaWindowMonthly')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        {(channelKey.quota_secondary_window ?? '') !== '' && (
                                            <>
                                                <div className="space-y-1">
                                                    <Label className="text-[11px] text-muted-foreground">{t('quotaSecondaryLimit')}</Label>
                                                    <Input
                                                        type="number"
                                                        min={0}
                                                        step="any"
                                                        value={channelKey.quota_secondary_limit ?? 0}
                                                        onChange={(e) => updateKeyField(channelKey.name, { quota_secondary_limit: Math.max(0, Number(e.target.value) || 0) })}
                                                        className="h-8 rounded-lg text-xs"
                                                    />
                                                </div>
                                                <div className="space-y-1">
                                                    <Label className="text-[11px] text-muted-foreground">{t('quotaSecondaryUsedOffset')}</Label>
                                                    <Input
                                                        type="number"
                                                        min={0}
                                                        step="any"
                                                        value={channelKey.quota_secondary_used_offset ?? 0}
                                                        onChange={(e) => updateKeyField(channelKey.name, { quota_secondary_used_offset: Math.max(0, Number(e.target.value) || 0) })}
                                                        className="h-8 rounded-lg text-xs"
                                                    />
                                                </div>
                                            </>
                                        )}
                                    </div>

                                    {state.balance_probe_preset !== '' && (
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 pt-0.5">
                                            <div className="space-y-1">
                                                <div className="flex items-center justify-between gap-2">
                                                    <Label className="text-[11px] text-muted-foreground">{t('probeTokenLabel')}</Label>
                                                    {(channelKey.probe_token ?? '') !== '' && (
                                                        <button
                                                            type="button"
                                                            onClick={() => updateKeyField(channelKey.name, { probe_token: '' })}
                                                            className="text-[11px] text-muted-foreground hover:text-destructive underline"
                                                        >
                                                            {t('probeTokenClear')}
                                                        </button>
                                                    )}
                                                </div>
                                                <Input
                                                    type="password"
                                                    autoComplete="off"
                                                    value={isMaskedSecret(channelKey.probe_token) ? '' : (channelKey.probe_token ?? '')}
                                                    onChange={(e) => updateKeyField(channelKey.name, { probe_token: e.target.value })}
                                                    placeholder={isMaskedSecret(channelKey.probe_token) ? t('probeTokenSavedPlaceholder') : t('probeTokenPlaceholder')}
                                                    className="h-8 rounded-lg font-mono text-xs"
                                                />
                                            </div>
                                            <div className="space-y-1">
                                                <Label className="text-[11px] text-muted-foreground">{t('probeAccountIdLabel')}</Label>
                                                <Input
                                                    value={channelKey.probe_account_id ?? ''}
                                                    onChange={(e) => updateKeyField(channelKey.name, { probe_account_id: e.target.value })}
                                                    placeholder={t('probeAccountIdPlaceholder')}
                                                    className="h-8 rounded-lg font-mono text-xs"
                                                />
                                            </div>
                                        </div>
                                    )}

                                    {(live?.configured || live?.probed_error) && (
                                        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg bg-background/70 px-2.5 py-1.5 text-[11px] text-muted-foreground">
                                            {live.primary && (
                                                <span>
                                                    {t('quotaLivePrimary', {
                                                        used: formatQuotaValue(live.primary.used, live.unit),
                                                        limit: formatQuotaValue(live.primary.limit, live.unit),
                                                        remaining: formatQuotaValue(live.primary.remaining, live.unit),
                                                    })}
                                                    {live.primary.reset_at ? ` · ${t('quotaResetIn', { time: formatResetCountdown(live.primary.reset_at) || 'soon' })}` : ''}
                                                </span>
                                            )}
                                            {live.secondary && (
                                                <span>
                                                    {t('quotaLiveSecondary', {
                                                        used: formatQuotaValue(live.secondary.used, live.unit),
                                                        limit: formatQuotaValue(live.secondary.limit, live.unit),
                                                        remaining: formatQuotaValue(live.secondary.remaining, live.unit),
                                                    })}
                                                </span>
                                            )}
                                            {live.probed_balance !== undefined && live.probed_balance !== null && !live.probed_error && (
                                                <span>
                                                    {t('quotaLiveProbed', {
                                                        balance: formatProbedSummary(live),
                                                    })}
                                                    {!live.primary && (live.probed_reset_at || live.reset_at)
                                                        ? ` · ${t('quotaResetIn', { time: formatResetCountdown(live.probed_reset_at || live.reset_at) || 'soon' })}`
                                                        : ''}
                                                </span>
                                            )}
                                            {live.probed_detail && !live.probed_error && (
                                                <span className="text-foreground/80">{live.probed_detail}</span>
                                            )}
                                            {live.probed_error && (
                                                <span className="text-destructive">{live.probed_error}</span>
                                            )}
                                        </div>
                                    )}
                                </div>
                            );
                        })()}
                    </div>
                ))}
            </div>
        </div>
    );
}

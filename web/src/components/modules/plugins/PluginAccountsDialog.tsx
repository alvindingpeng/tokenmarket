import { useEffect, useMemo, useState } from 'react';
import { useTranslations } from 'use-intl';
import { toast } from 'sonner';
import {
    Activity,
    CalendarCheck,
    ExternalLink,
    KeyRound,
    Loader2,
    Plus,
    RefreshCw,
} from 'lucide-react';
import {
    useEnsurePluginChannel,
    usePluginCheckin,
    usePluginProviders,
    useUpdatePluginOptions,
    type PluginChannelBrief,
    type PluginProviderDesc,
} from '@/api/plugin';
import {
    useChannelDetail,
    useChannelQuotaStatus,
    useProbeChannelBalance,
    type ChannelKeyQuotaStatus,
} from '@/api/channel';
import { useSettingStore } from '@/stores/setting';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import {
    MorphingDialog,
    MorphingDialogContainer,
    MorphingDialogContent,
    MorphingDialogDescription,
    MorphingDialogTitle,
    MorphingDialogTrigger,
    useMorphingDialog,
} from '@/components/ui/morphing-dialog';
import { PluginSignInForm } from '@/components/modules/channel/PluginSignInDialog';

function localizedText(base: string, map?: Record<string, string>, locale?: string) {
    if (!map) return base;
    if (locale === 'zh_hant') return map['zh-TW'] || map['zh-Hant'] || map.zh || base;
    if (locale === 'zh_hans') return map.zh || map['zh-CN'] || base;
    return base;
}

function formatQuotaSummary(live?: ChannelKeyQuotaStatus) {
    if (!live || live.probed_balance === undefined || live.probed_balance === null) return '';
    if (live.probed_currency === 'CREDITS') {
        if (live.probed_limit && live.probed_limit > 0) {
            return `${Math.round(live.probed_balance)} / ${Math.round(live.probed_limit)} cr (${Math.round(live.remaining_ratio * 100)}%)`;
        }
        return `${Math.round(live.probed_balance)} cr`;
    }
    const cur = live.probed_currency && live.probed_currency !== 'USD' ? `${live.probed_currency} ` : '$';
    return `${cur}${live.probed_balance.toFixed(2)}`;
}

export function PluginAccountsDialog({
    providerIds,
    pluginName,
    installedId,
    currentOptions,
    onGoToChannel,
}: {
    providerIds: string[];
    pluginName: string;
    installedId?: number;
    currentOptions?: Record<string, unknown>;
    onGoToChannel: () => void;
}) {
    const t = useTranslations('plugins');

    return (
        <MorphingDialog>
            <MorphingDialogTrigger className="inline-flex">
                <Button type="button" size="sm" variant="default" className="h-7 rounded-lg px-2.5 text-xs gap-1">
                    <KeyRound className="size-3" />
                    {t('manageAccounts')}
                </Button>
            </MorphingDialogTrigger>
            <MorphingDialogContainer>
                <MorphingDialogContent className="relative w-full max-w-xl rounded-2xl border bg-card p-6 shadow-lg">
                    <PluginAccountsDialogBody
                        providerIds={providerIds}
                        pluginName={pluginName}
                        installedId={installedId}
                        currentOptions={currentOptions}
                        onGoToChannel={onGoToChannel}
                    />
                </MorphingDialogContent>
            </MorphingDialogContainer>
        </MorphingDialog>
    );
}

function PluginAccountsDialogBody({
    providerIds,
    pluginName,
    installedId,
    currentOptions,
    onGoToChannel,
}: {
    providerIds: string[];
    pluginName: string;
    installedId?: number;
    currentOptions?: Record<string, unknown>;
    onGoToChannel: () => void;
}) {
    const t = useTranslations('plugins');
    const locale = useSettingStore((s) => s.locale);
    const { setIsOpen } = useMorphingDialog();

    const providersQuery = usePluginProviders();
    const ensureChannel = useEnsurePluginChannel();
    const probeBalance = useProbeChannelBalance();
    const pluginCheckin = usePluginCheckin();
    const updateOptions = useUpdatePluginOptions();

    const [activeProviderId, setActiveProviderId] = useState(providerIds[0] ?? '');
    const [channels, setChannels] = useState<PluginChannelBrief[]>([]);
    const [channelId, setChannelId] = useState<number | undefined>(undefined);
    const [autoCreated, setAutoCreated] = useState(false);
    const [addingAccount, setAddingAccount] = useState(false);
    const [localOptions, setLocalOptions] = useState<Record<string, unknown>>(currentOptions ?? {});

    const provider: PluginProviderDesc | undefined = useMemo(
        () => (providersQuery.data ?? []).find((p) => p.id === activeProviderId),
        [providersQuery.data, activeProviderId],
    );

    useEffect(() => {
        if (!activeProviderId) return;
        setChannelId(undefined);
        setAddingAccount(false);
        ensureChannel.mutate(activeProviderId, {
            onSuccess: (res) => {
                setChannels(res.channels ?? []);
                setChannelId(res.channel_id);
                setAutoCreated(res.created);
            },
            onError: (err) => toast.error(err.message),
        });
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [activeProviderId]);

    const detailQuery = useChannelDetail(channelId);
    const quotaQuery = useChannelQuotaStatus(channelId, Boolean(channelId && channelId > 0));

    const keys = detailQuery.data?.keys ?? [];
    const existingKeyNames = useMemo(() => keys.map((k) => k.name), [keys]);
    const quotaByKeyName = useMemo(
        () => new Map<string, ChannelKeyQuotaStatus>((quotaQuery.data ?? []).map((item) => [item.key_name, item])),
        [quotaQuery.data],
    );

    const handleToggleOption = (key: string, nextVal: boolean) => {
        if (!installedId) return;
        const next = { ...localOptions, [key]: nextVal };
        setLocalOptions(next);
        updateOptions.mutate(
            { id: installedId, options: next },
            {
                onSuccess: () => toast.success(t('optionsSaved')),
                onError: (e) => {
                    setLocalOptions(localOptions);
                    toast.error(e.message);
                },
            },
        );
    };

    const handleProbeBalance = (keyName?: string) => {
        if (!channelId) return;
        probeBalance.mutate(
            { id: channelId, key_name: keyName },
            {
                onSuccess: () => {
                    toast.success(t('balanceProbed'));
                    void quotaQuery.refetch();
                },
                onError: (e) => toast.error(e.message),
            },
        );
    };

    const handleCheckin = (keyName?: string) => {
        if (!channelId) return;
        pluginCheckin.mutate(
            { channel_id: channelId, key_name: keyName },
            {
                onSuccess: (results) => {
                    const okCount = results.filter((r) => r.ok).length;
                    toast.success(t('checkinDone', { ok: okCount, total: results.length }));
                    void quotaQuery.refetch();
                },
                onError: (e) => toast.error(e.message),
            },
        );
    };

    return (
        <div className="space-y-4">
            <div>
                <MorphingDialogTitle className="text-base font-semibold">
                    {t('accountsTitle', { name: provider?.name || pluginName })}
                </MorphingDialogTitle>
                <MorphingDialogDescription className="mt-1 text-xs text-muted-foreground">
                    {t('accountsSubtitle')}
                </MorphingDialogDescription>
            </div>

            {/* Provider selector when a package exposes multiple providers */}
            {providerIds.length > 1 && (
                <div className="space-y-1.5">
                    <Label className="text-xs">{t('selectProvider')}</Label>
                    <Select value={activeProviderId} onValueChange={setActiveProviderId}>
                        <SelectTrigger className="rounded-xl">
                            <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                            {providerIds.map((pid) => (
                                <SelectItem key={pid} value={pid}>
                                    {pid}
                                </SelectItem>
                            ))}
                        </SelectContent>
                    </Select>
                </div>
            )}

            {/* Backing Channel info / switcher */}
            {ensureChannel.isPending ? (
                <div className="flex items-center gap-2 rounded-xl border border-border bg-muted/30 px-3 py-3 text-xs text-muted-foreground">
                    <Loader2 className="size-3.5 animate-spin" />
                    {t('preparingChannel')}
                </div>
            ) : channelId ? (
                <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-muted/20 px-3 py-2">
                        <div className="flex flex-wrap items-center gap-2 text-xs">
                            <span className="text-muted-foreground">{t('boundChannel')}:</span>
                            {channels.length > 1 ? (
                                <Select value={String(channelId)} onValueChange={(v) => setChannelId(Number(v))}>
                                    <SelectTrigger className="h-7 w-44 rounded-lg text-xs">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        {channels.map((ch) => (
                                            <SelectItem key={ch.id} value={String(ch.id)}>
                                                {ch.name} ({ch.key_count})
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            ) : (
                                <span className="font-medium">{detailQuery.data?.name || channels[0]?.name}</span>
                            )}
                            {autoCreated && (
                                <Badge variant="outline" className="border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-[10px]">
                                    {t('channelAutoCreated')}
                                </Badge>
                            )}
                        </div>
                        <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            onClick={() => {
                                setIsOpen(false);
                                onGoToChannel();
                            }}
                            className="h-7 rounded-lg px-2.5 text-xs gap-1"
                        >
                            <ExternalLink className="size-3" />
                            {t('goDetectModels')}
                        </Button>
                    </div>

                    {/* Plugin-declared auth.options switches */}
                    {installedId && (provider?.options ?? []).length > 0 && (
                        <div className="space-y-2 rounded-xl border border-border bg-muted/20 p-3">
                            <p className="text-xs font-medium">{t('pluginOptionsTitle')}</p>
                            {(provider?.options ?? []).map((opt) => {
                                const checked =
                                    typeof localOptions[opt.key] === 'boolean'
                                        ? Boolean(localOptions[opt.key])
                                        : Boolean(opt.default);
                                return (
                                    <label key={opt.key} className="flex items-start justify-between gap-3 cursor-pointer">
                                        <div className="space-y-0.5">
                                            <span className="text-xs font-medium">
                                                {localizedText(opt.label, opt.labels, locale)}
                                            </span>
                                            {(opt.description || opt.descriptions) && (
                                                <p className="text-[11px] text-muted-foreground">
                                                    {localizedText(opt.description ?? '', opt.descriptions, locale)}
                                                </p>
                                            )}
                                        </div>
                                        <Switch
                                            checked={checked}
                                            disabled={updateOptions.isPending}
                                            onCheckedChange={(v) => handleToggleOption(opt.key, v)}
                                        />
                                    </label>
                                );
                            })}
                        </div>
                    )}

                    {/* Inline sign-in flow OR accounts list */}
                    {addingAccount ? (
                        <div className="rounded-xl border border-border bg-muted/15 p-3">
                            <p className="text-xs font-medium">{t('addAccountTitle')}</p>
                            <PluginSignInForm
                                channelId={channelId}
                                providerId={activeProviderId}
                                existingKeyNames={existingKeyNames}
                                onCancel={() => setAddingAccount(false)}
                                onSuccess={() => {
                                    setAddingAccount(false);
                                    void detailQuery.refetch();
                                    void quotaQuery.refetch();
                                }}
                            />
                        </div>
                    ) : (
                        <div className="space-y-2.5">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                                <span className="text-xs font-medium">
                                    {t('signedInAccounts', { count: keys.length })}
                                </span>
                                <div className="flex flex-wrap items-center gap-1.5">
                                    {provider?.has_usage && keys.length > 0 && (
                                        <Button
                                            type="button"
                                            size="sm"
                                            variant="outline"
                                            disabled={probeBalance.isPending}
                                            onClick={() => handleProbeBalance()}
                                            className="h-7 rounded-lg px-2 text-xs gap-1"
                                        >
                                            {probeBalance.isPending ? (
                                                <Loader2 className="size-3 animate-spin" />
                                            ) : (
                                                <Activity className="size-3" />
                                            )}
                                            {t('probeBalance')}
                                        </Button>
                                    )}
                                    {provider?.has_checkin && keys.length > 0 && (
                                        <Button
                                            type="button"
                                            size="sm"
                                            variant="outline"
                                            disabled={pluginCheckin.isPending}
                                            onClick={() => handleCheckin()}
                                            className="h-7 rounded-lg px-2 text-xs gap-1"
                                        >
                                            {pluginCheckin.isPending ? (
                                                <Loader2 className="size-3 animate-spin" />
                                            ) : (
                                                <CalendarCheck className="size-3" />
                                            )}
                                            {t('dailyCheckin')}
                                        </Button>
                                    )}
                                    <Button
                                        type="button"
                                        size="sm"
                                        onClick={() => setAddingAccount(true)}
                                        className="h-7 rounded-lg px-2.5 text-xs gap-1"
                                    >
                                        <Plus className="size-3" />
                                        {t('addAccountBtn')}
                                    </Button>
                                </div>
                            </div>

                            {detailQuery.isLoading ? (
                                <div className="flex items-center gap-2 py-4 text-xs text-muted-foreground">
                                    <RefreshCw className="size-3.5 animate-spin" />
                                    {t('loadingAccounts')}
                                </div>
                            ) : keys.length === 0 ? (
                                <div className="rounded-xl border border-dashed border-border p-4 text-center text-xs text-muted-foreground">
                                    {t('noAccountsYet')}
                                </div>
                            ) : (
                                <div className="max-h-56 space-y-1.5 overflow-y-auto pr-0.5">
                                    {keys.map((k) => {
                                        const live = quotaByKeyName.get(k.name);
                                        const summary = formatQuotaSummary(live);
                                        return (
                                            <div
                                                key={k.name}
                                                className="flex items-center justify-between gap-2 rounded-xl border border-border bg-background/70 px-3 py-2 text-xs"
                                            >
                                                <div className="min-w-0">
                                                    <div className="flex items-center gap-2">
                                                        <span className="font-mono font-medium truncate">{k.name}</span>
                                                        <Badge variant={k.enabled ? 'secondary' : 'outline'} className="text-[10px]">
                                                            {k.enabled ? t('enabled') : t('disabled')}
                                                        </Badge>
                                                    </div>
                                                    {summary && (
                                                        <p className="mt-0.5 text-[11px] text-emerald-700 dark:text-emerald-300 font-mono">
                                                            {summary}
                                                        </p>
                                                    )}
                                                    {live?.probed_error && (
                                                        <p className="mt-0.5 text-[11px] text-destructive truncate">
                                                            {live.probed_error}
                                                        </p>
                                                    )}
                                                </div>
                                                <div className="flex items-center gap-1 shrink-0">
                                                    {provider?.has_usage && (
                                                        <Button
                                                            type="button"
                                                            size="sm"
                                                            variant="ghost"
                                                            disabled={probeBalance.isPending}
                                                            onClick={() => handleProbeBalance(k.name)}
                                                            className="h-6 rounded-md px-1.5 text-[11px]"
                                                        >
                                                            <Activity className="size-3" />
                                                        </Button>
                                                    )}
                                                    {provider?.has_checkin && (
                                                        <Button
                                                            type="button"
                                                            size="sm"
                                                            variant="ghost"
                                                            disabled={pluginCheckin.isPending}
                                                            onClick={() => handleCheckin(k.name)}
                                                            className="h-6 rounded-md px-1.5 text-[11px]"
                                                        >
                                                            <CalendarCheck className="size-3" />
                                                        </Button>
                                                    )}
                                                </div>
                                            </div>
                                        );
                                    })}
                                </div>
                            )}
                        </div>
                    )}
                </div>
            ) : null}

            <div className="flex justify-end pt-1">
                <Button type="button" variant="outline" size="sm" onClick={() => setIsOpen(false)} className="rounded-xl">
                    {t('close')}
                </Button>
            </div>
        </div>
    );
}

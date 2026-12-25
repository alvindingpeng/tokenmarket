import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { toast } from 'sonner';
import {
    Blocks,
    CheckCircle2,
    ChevronLeft,
    ChevronRight,
    Download,
    ExternalLink,
    HardDrive,
    KeyRound,
    Loader2,
    Plus,
    RefreshCw,
    Search,
    Star,
    Trash2,
} from 'lucide-react';
import {
    useInstalledPlugins,
    useInstallPlugin,
    usePluginMarket,
    useRefreshPluginMarket,
    useTogglePlugin,
    useUninstallPlugin,
    type PluginMarketItem,
} from '@/api/plugin';
import { PluginAccountsDialog } from './PluginAccountsDialog';
import { useSettingStore } from '@/stores/setting';
import { useAppStore } from '@/stores/app';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Label } from '@/components/ui/label';
import { ListErrorState } from '@/components/common/ListErrorState';
import {
    MorphingDialog,
    MorphingDialogContainer,
    MorphingDialogContent,
    MorphingDialogDescription,
    MorphingDialogTitle,
    MorphingDialogTrigger,
    useMorphingDialog,
} from '@/components/ui/morphing-dialog';

type FilterTab = 'all' | 'official' | 'installed' | 'native' | 'paste_callback';

const PAGE_SIZE_OPTIONS = [24, 48, 96] as const;

function buildPageNumbers(current: number, total: number): (number | 'ellipsis')[] {
    if (total <= 7) {
        return Array.from({ length: total }, (_, i) => i + 1);
    }
    const pages: (number | 'ellipsis')[] = [1];
    const left = Math.max(2, current - 1);
    const right = Math.min(total - 1, current + 1);
    if (left > 2) pages.push('ellipsis');
    for (let p = left; p <= right; p++) pages.push(p);
    if (right < total - 1) pages.push('ellipsis');
    pages.push(total);
    return pages;
}

function ManualInstallDialogBody({
    installing,
    onInstall,
}: {
    installing: boolean;
    onInstall: (spec: string, onSuccess: () => void) => void;
}) {
    const t = useTranslations('plugins');
    const { setIsOpen } = useMorphingDialog();
    const [manualSpec, setManualSpec] = useState('');

    return (
        <>
            <MorphingDialogTitle className="text-base font-semibold">{t('manualInstallTitle')}</MorphingDialogTitle>
            <MorphingDialogDescription className="mt-1 text-xs text-muted-foreground">
                {t('manualInstallHint')}
            </MorphingDialogDescription>
            <div className="mt-4 space-y-3">
                <div className="space-y-1.5">
                    <Label>{t('packageSpecLabel')}</Label>
                    <Input
                        value={manualSpec}
                        onChange={(e) => setManualSpec(e.target.value)}
                        placeholder="@magpie-community/opencode-opendesign-auth"
                        className="rounded-xl font-mono text-xs"
                    />
                </div>
                <div className="flex justify-end gap-2">
                    <Button type="button" variant="outline" onClick={() => setIsOpen(false)} className="rounded-xl">
                        {t('cancel')}
                    </Button>
                    <Button
                        type="button"
                        disabled={!manualSpec.trim() || installing}
                        onClick={() =>
                            onInstall(manualSpec, () => {
                                setManualSpec('');
                                setIsOpen(false);
                            })
                        }
                        className="rounded-xl gap-1.5"
                    >
                        {installing && <Loader2 className="size-3.5 animate-spin" />}
                        {t('installNow')}
                    </Button>
                </div>
            </div>
        </>
    );
}

export function Plugins() {
    const t = useTranslations('plugins');
    const locale = useSettingStore((s) => s.locale);
    const setCurrentPage = useAppStore((s) => s.setCurrentPage);

    const scrollRef = useRef<HTMLDivElement>(null);
    const [search, setSearch] = useState('');
    const [debouncedSearch, setDebouncedSearch] = useState('');
    const [tab, setTab] = useState<FilterTab>('all');
    const [sortBy, setSortBy] = useState<'default' | 'stars' | 'name'>('default');
    const [page, setPage] = useState(1);
    const [pageSize, setPageSize] = useState<number>(24);
    const [installingPkg, setInstallingPkg] = useState<string | null>(null);

    useEffect(() => {
        const timer = window.setTimeout(() => {
            setDebouncedSearch(search.trim());
            setPage(1);
        }, 200);
        return () => window.clearTimeout(timer);
    }, [search]);

    const marketQuery = usePluginMarket({ page, pageSize, tab, q: debouncedSearch, sort: sortBy });
    const installedQuery = useInstalledPlugins();
    const refreshMarket = useRefreshPluginMarket();
    const installPlugin = useInstallPlugin();
    const togglePlugin = useTogglePlugin();
    const uninstallPlugin = useUninstallPlugin();

    const installedById = useMemo(
        () => new Map((installedQuery.data?.items ?? []).map((x) => [x.id, x])),
        [installedQuery.data],
    );

    const runtime = marketQuery.data?.runtime;
    const pageItems = useMemo(
        () => (marketQuery.data?.items ?? []).filter((item) => item.cloud_support !== 'desktop_only' || item.installed),
        [marketQuery.data],
    );
    const filteredTotal = marketQuery.data?.total ?? pageItems.length;
    const catalogTotal = marketQuery.data?.catalog_total ?? filteredTotal;
    const installedCount = marketQuery.data?.installed_count ?? installedQuery.data?.items?.length ?? 0;
    const totalPages = Math.max(1, marketQuery.data?.total_pages ?? Math.ceil(filteredTotal / pageSize));
    const currentPage = Math.min(page, totalPages);

    const goToPage = (next: number) => {
        const clamped = Math.max(1, Math.min(totalPages, next));
        setPage(clamped);
        scrollRef.current?.scrollTo({ top: 0, behavior: 'smooth' });
    };

    const summaryFor = (item: PluginMarketItem) => {
        if (locale === 'zh_hans' || locale === 'zh_hant') {
            return item.summary?.zh || item.summary?.en || '';
        }
        return item.summary?.en || item.summary?.zh || '';
    };

    const handleInstall = (pkg: string, onSuccess?: () => void) => {
        const target = pkg.trim();
        if (!target) return;
        setInstallingPkg(target);
        installPlugin.mutate(target, {
            onSuccess: (res) => {
                toast.success(t('installSuccess', { name: res.name || res.package }));
                onSuccess?.();
            },
            onError: (err) => toast.error(err.message),
            onSettled: () => setInstallingPkg(null),
        });
    };

    const renderSupportBadge = (support: PluginMarketItem['cloud_support']) => {
        switch (support) {
            case 'native':
                return (
                    <Badge variant="outline" className="border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-[11px]">
                        {t('supportNative')}
                    </Badge>
                );
            case 'paste_callback':
                return (
                    <Badge variant="outline" className="border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300 text-[11px]">
                        {t('supportPasteCallback')}
                    </Badge>
                );
            default:
                return (
                    <Badge variant="outline" className="border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300 text-[11px]">
                        {t('supportDesktopOnly')}
                    </Badge>
                );
        }
    };

    if (marketQuery.isError) {
        return <ListErrorState onRetry={() => marketQuery.refetch()} retrying={marketQuery.isFetching} />;
    }

    return (
        <div ref={scrollRef} className="flex flex-col gap-4 h-full min-h-0 overflow-y-auto pb-8 px-1">
            {/* Header & Runtime Banner */}
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-border bg-card/70 px-4 py-3">
                <div className="flex flex-wrap items-center gap-3">
                    <div className="flex items-center gap-2 text-sm font-medium">
                        <Blocks className="size-4 text-primary" />
                        <span>{t('subtitle')}</span>
                    </div>
                    {runtime && (
                        <Badge
                            variant="outline"
                            className={
                                runtime.available
                                    ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-xs'
                                    : 'border-destructive/30 bg-destructive/10 text-destructive text-xs'
                            }
                        >
                            {runtime.available
                                ? `${runtime.runtime === 'bun' ? 'Bun' : 'Node'} ${runtime.version ?? ''} · ${runtime.running ? t('hostRunning') : t('hostStandby')}`
                                : t('runtimeMissing')}
                        </Badge>
                    )}
                    <Badge variant="secondary" className="text-xs">
                        {t('installedSummary', { count: installedCount, total: catalogTotal })}
                    </Badge>
                </div>

                <div className="flex items-center gap-2">
                    <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={refreshMarket.isPending}
                        onClick={() => refreshMarket.mutate(undefined, {
                            onSuccess: () => toast.success(t('marketRefreshed')),
                            onError: (e) => toast.error(e.message),
                        })}
                        className="rounded-xl gap-1.5"
                    >
                        <RefreshCw className={`size-3.5 ${refreshMarket.isPending ? 'animate-spin' : ''}`} />
                        {t('refreshMarket')}
                    </Button>

                    <MorphingDialog>
                        <MorphingDialogTrigger className="inline-flex">
                            <Button type="button" size="sm" className="rounded-xl gap-1.5">
                                <Plus className="size-3.5" />
                                {t('manualInstall')}
                            </Button>
                        </MorphingDialogTrigger>
                        <MorphingDialogContainer>
                            <MorphingDialogContent className="relative w-full max-w-md rounded-2xl border bg-card p-6 shadow-lg">
                                <ManualInstallDialogBody
                                    installing={installingPkg !== null}
                                    onInstall={handleInstall}
                                />
                            </MorphingDialogContent>
                        </MorphingDialogContainer>
                    </MorphingDialog>
                </div>
            </div>

            {/* Search & Filter Tabs */}
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="relative w-full sm:w-80">
                    <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                    <Input
                        value={search}
                        onChange={(e) => setSearch(e.target.value)}
                        placeholder={t('searchPlaceholder')}
                        className="pl-9 rounded-xl"
                    />
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                    {([
                        ['all', t('tabAll')],
                        ['official', t('tabOfficial')],
                        ['installed', t('tabInstalled')],
                        ['native', t('tabNative')],
                        ['paste_callback', t('tabPasteCallback')],
                    ] as [FilterTab, string][]).map(([id, label]) => (
                        <Button
                            key={id}
                            type="button"
                            size="sm"
                            variant={tab === id ? 'default' : 'outline'}
                            onClick={() => {
                                setTab(id);
                                setPage(1);
                            }}
                            className="h-8 rounded-xl text-xs"
                        >
                            {label}
                        </Button>
                    ))}
                    <span className="mx-1 h-4 w-px bg-border" aria-hidden="true" />
                    {([
                        ['default', t('sortDefault')],
                        ['stars', t('sortStars')],
                        ['name', t('sortName')],
                    ] as ['default' | 'stars' | 'name', string][]).map(([id, label]) => (
                        <Button
                            key={id}
                            type="button"
                            size="sm"
                            variant={sortBy === id ? 'secondary' : 'ghost'}
                            onClick={() => {
                                setSortBy(id);
                                setPage(1);
                            }}
                            className="h-8 rounded-xl px-2.5 text-xs"
                        >
                            {label}
                        </Button>
                    ))}
                </div>
            </div>

            {/* Plugin Cards Grid */}
            <div className={`grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3 transition-opacity ${marketQuery.isFetching ? 'opacity-70' : ''}`}>
                {pageItems.map((item) => {
                    const busy = installingPkg === item.package;
                    const desktopOnly = item.cloud_support === 'desktop_only';
                    return (
                        <div
                            key={item.package}
                            className="flex flex-col justify-between gap-3 rounded-2xl border border-border bg-card p-4 shadow-xs transition-colors hover:border-border/80"
                        >
                            <div className="space-y-2.5">
                                <div className="flex items-start justify-between gap-2">
                                    <div className="flex items-center gap-2.5 min-w-0">
                                        <div className="flex size-9 shrink-0 items-center justify-center overflow-hidden rounded-xl border border-border bg-muted/40">
                                            {item.icon && (item.icon.startsWith('https://') || item.icon.startsWith('data:image/')) ? (
                                                <img src={item.icon} alt="" className="size-5 object-contain" />
                                            ) : (
                                                <Blocks className="size-4 text-muted-foreground" />
                                            )}
                                        </div>
                                        <div className="min-w-0">
                                            <div className="flex items-center gap-1.5">
                                                <h3 className="truncate text-sm font-semibold">{item.name || item.package}</h3>
                                                {item.loaded_version && (
                                                    <span className="text-[11px] font-mono text-muted-foreground">v{item.loaded_version}</span>
                                                )}
                                                {(item.stars ?? 0) > 0 && (
                                                    <span className="inline-flex shrink-0 items-center gap-0.5 text-[11px] text-amber-600 dark:text-amber-400">
                                                        <Star className="size-3 fill-current" />
                                                        {item.stars}
                                                    </span>
                                                )}
                                            </div>
                                            <div className="flex items-center gap-1.5 min-w-0">
                                                <p className="truncate text-[11px] font-mono text-muted-foreground">{item.package}</p>
                                                {item.url && item.url.startsWith('https://') && (
                                                    <a
                                                        href={item.url}
                                                        target="_blank"
                                                        rel="noreferrer"
                                                        className="shrink-0 text-muted-foreground/70 hover:text-foreground"
                                                        title={item.repo || item.url}
                                                    >
                                                        <ExternalLink className="size-3" />
                                                    </a>
                                                )}
                                            </div>
                                        </div>
                                    </div>
                                    {renderSupportBadge(item.cloud_support)}
                                </div>

                                {summaryFor(item) && (
                                    <p className="text-xs text-muted-foreground leading-relaxed line-clamp-3">
                                        {summaryFor(item)}
                                    </p>
                                )}

                                {(item.providers ?? []).length > 0 && (
                                    <div className="flex flex-wrap gap-1">
                                        {(item.providers ?? []).map((pid) => (
                                            <span
                                                key={pid}
                                                className="inline-flex items-center gap-1 rounded-md border border-border bg-muted/40 px-1.5 py-0.5 text-[11px] font-mono text-foreground/80"
                                            >
                                                <KeyRound className="size-2.5 opacity-60" />
                                                {pid}
                                            </span>
                                        ))}
                                    </div>
                                )}

                                {item.load_error && (
                                    <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-2.5 py-1.5 text-[11px] text-destructive break-all">
                                        {item.load_error}
                                    </div>
                                )}
                            </div>

                            <div className="flex items-center justify-between gap-2 border-t border-border/60 pt-2.5">
                                {item.installed && item.installed_id ? (
                                    <>
                                        <div className="flex items-center gap-2">
                                            <Switch
                                                checked={item.enabled}
                                                disabled={togglePlugin.isPending}
                                                onCheckedChange={(checked) =>
                                                    togglePlugin.mutate(
                                                        { id: item.installed_id!, enabled: checked },
                                                        { onError: (e) => toast.error(e.message) },
                                                    )
                                                }
                                            />
                                            <span className="text-xs text-muted-foreground">
                                                {item.enabled ? t('enabled') : t('disabled')}
                                            </span>
                                        </div>
                                        <div className="flex items-center gap-1.5">
                                            {item.enabled && !item.load_error && (() => {
                                                const inst = installedById.get(item.installed_id!);
                                                const pids = (inst?.providers?.length ? inst.providers : item.providers) ?? [];
                                                if (pids.length === 0) return null;
                                                return (
                                                    <PluginAccountsDialog
                                                        providerIds={pids}
                                                        pluginName={item.name || item.package}
                                                        installedId={item.installed_id}
                                                        currentOptions={inst?.options}
                                                        onGoToChannel={() => setCurrentPage('channel')}
                                                    />
                                                );
                                            })()}
                                            <Button
                                                type="button"
                                                size="sm"
                                                variant="outline"
                                                onClick={() => setCurrentPage('channel')}
                                                className="h-7 rounded-lg px-2.5 text-xs gap-1"
                                            >
                                                <ExternalLink className="size-3" />
                                                {t('openChannel')}
                                            </Button>
                                            <Button
                                                type="button"
                                                size="sm"
                                                variant="ghost"
                                                disabled={busy || installingPkg !== null}
                                                title={t('upgradePlugin')}
                                                onClick={() => handleInstall(item.package)}
                                                className="h-7 rounded-lg px-2 text-xs text-muted-foreground hover:text-foreground"
                                            >
                                                <RefreshCw className={`size-3.5 ${busy ? 'animate-spin' : ''}`} />
                                            </Button>
                                            <Button
                                                type="button"
                                                size="sm"
                                                variant="ghost"
                                                disabled={uninstallPlugin.isPending}
                                                onClick={() =>
                                                    uninstallPlugin.mutate(item.installed_id!, {
                                                        onSuccess: () => toast.success(t('uninstalled')),
                                                        onError: (e) => toast.error(e.message),
                                                    })
                                                }
                                                className="h-7 rounded-lg px-2 text-xs text-muted-foreground hover:text-destructive"
                                            >
                                                <Trash2 className="size-3.5" />
                                            </Button>
                                        </div>
                                    </>
                                ) : (
                                    <div className="flex w-full items-center justify-between gap-2">
                                        <span className="text-[11px] text-muted-foreground flex items-center gap-1">
                                            {desktopOnly ? (
                                                <>
                                                    <HardDrive className="size-3" />
                                                    {t('desktopHintShort')}
                                                </>
                                            ) : (
                                                <>
                                                    <CheckCircle2 className="size-3 text-emerald-600/80" />
                                                    {t('cloudReadyShort')}
                                                </>
                                            )}
                                        </span>
                                        <Button
                                            type="button"
                                            size="sm"
                                            variant={desktopOnly ? 'outline' : 'default'}
                                            disabled={busy || installingPkg !== null}
                                            onClick={() => handleInstall(item.package)}
                                            className="h-7 rounded-lg px-3 text-xs gap-1.5"
                                        >
                                            {busy ? <Loader2 className="size-3 animate-spin" /> : <Download className="size-3" />}
                                            {t('installNow')}
                                        </Button>
                                    </div>
                                )}
                            </div>
                        </div>
                    );
                })}
            </div>
            {filteredTotal > 0 && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-border bg-card/70 px-4 py-2.5">
                    <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
                        <span>{t('pageInfo', { total: filteredTotal, page: currentPage, totalPages })}</span>
                        <div className="flex items-center gap-1">
                            {PAGE_SIZE_OPTIONS.map((size) => (
                                <Button
                                    key={size}
                                    type="button"
                                    size="sm"
                                    variant={pageSize === size ? 'secondary' : 'ghost'}
                                    onClick={() => {
                                        setPageSize(size);
                                        setPage(1);
                                        scrollRef.current?.scrollTo({ top: 0, behavior: 'smooth' });
                                    }}
                                    className="h-7 rounded-lg px-2 text-xs"
                                >
                                    {t('perPage', { size })}
                                </Button>
                            ))}
                        </div>
                    </div>
                    {totalPages > 1 && (
                        <div className="flex flex-wrap items-center gap-1">
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                disabled={currentPage <= 1 || marketQuery.isFetching}
                                onClick={() => goToPage(currentPage - 1)}
                                className="h-8 rounded-xl px-2.5 text-xs gap-1"
                            >
                                <ChevronLeft className="size-3.5" />
                                {t('prevPage')}
                            </Button>
                            {buildPageNumbers(currentPage, totalPages).map((entry, idx) =>
                                entry === 'ellipsis' ? (
                                    <span key={`e-${idx}`} className="px-1.5 text-xs text-muted-foreground">
                                        …
                                    </span>
                                ) : (
                                    <Button
                                        key={entry}
                                        type="button"
                                        size="sm"
                                        variant={entry === currentPage ? 'default' : 'outline'}
                                        disabled={marketQuery.isFetching}
                                        onClick={() => goToPage(entry)}
                                        className="h-8 min-w-8 rounded-xl px-2 text-xs"
                                    >
                                        {entry}
                                    </Button>
                                ),
                            )}
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                disabled={currentPage >= totalPages || marketQuery.isFetching}
                                onClick={() => goToPage(currentPage + 1)}
                                className="h-8 rounded-xl px-2.5 text-xs gap-1"
                            >
                                {t('nextPage')}
                                <ChevronRight className="size-3.5" />
                            </Button>
                        </div>
                    )}
                </div>
            )}
        </div>
    );
}

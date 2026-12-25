import { lazy, Suspense, useMemo, useState } from 'react';
import { ArrowUpAZ, ShieldCheck, LayoutGrid, Loader2, RotateCcw, AlertTriangle } from 'lucide-react';
import { useTranslations } from 'use-intl';
import { useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { resetChannelBreaker, useChannelStats, type ChannelStatsFormatted } from '@/api/channel';
import { useAuth } from '@/api/user';
import { PageActions, usePageActionsStore } from '@/components/common/PageActions';
import { MorphingDialogDescription } from '@/components/ui/morphing-dialog';
import { Button } from '@/components/ui/button';
import { Card } from './Card';
import { isBroken } from './breaker';
import { AccountImport } from './AccountImport';
import { AccountImportBatch } from './AccountImportBatch';
import { VirtualizedGrid } from '@/components/common/VirtualizedGrid';
import { ListErrorState } from '@/components/common/ListErrorState';

const ChannelForm = lazy(() => import('./Form').then((m) => ({ default: m.ChannelForm })));
const ChannelReviewQueue = lazy(() => import('./Review').then((m) => ({ default: m.ChannelReviewQueue })));

function isChannelBroken(ch: ChannelStatsFormatted): boolean {
    return (
        isBroken(ch.disabledUntil) ||
        (ch.broken_key_names?.length ?? 0) > 0 ||
        ch.models.some((m) => isBroken(m.disabledUntil))
    );
}

// ChannelActions 向稳定顶栏提供渠道页面的搜索、视图选项和创建入口。
export function ChannelActions() {
    const t = useTranslations('toolbar');
    const searchTerm = usePageActionsStore((state) => state.searchTerms.channel || '');
    const layout = usePageActionsStore((state) => state.layouts.channel || 'grid');
    const sortOrder = usePageActionsStore((state) => state.sortOrders.channel === 'desc' ? 'desc' : 'asc');
    const filter = usePageActionsStore((state) => state.channelFilter);
    const setSearchTerm = usePageActionsStore((state) => state.setSearchTerm);
    const setLayout = usePageActionsStore((state) => state.setLayout);
    const setSort = usePageActionsStore((state) => state.setSort);
    const setFilter = usePageActionsStore((state) => state.setChannelFilter);

    return (
        <PageActions
            searchTerm={searchTerm}
            onSearchTermChange={(value) => setSearchTerm('channel', value)}
            layout={layout}
            onLayoutChange={(value) => setLayout('channel', value)}
            sortOptions={[
                { value: 'asc', label: t('popover.nameAsc'), icon: ArrowUpAZ },
                { value: 'desc', label: t('popover.nameDesc'), icon: ArrowUpAZ },
            ]}
            sortValue={sortOrder}
            onSortChange={(value) => {
                if (value === 'asc' || value === 'desc') setSort('channel', value);
            }}
            filterOptions={[
                { value: 'all', label: t('popover.filter.channel.all') },
                { value: 'enabled', label: t('popover.filter.channel.enabled') },
                { value: 'disabled', label: t('popover.filter.channel.disabled') },
                { value: 'broken', label: t('popover.filter.channel.broken') },
            ]}
            filterValue={filter}
            onFilterChange={(value) => {
                if (value === 'all' || value === 'enabled' || value === 'disabled' || value === 'broken') setFilter(value);
            }}
        >
            <div className="w-screen max-w-full md:max-w-3xl flex flex-col">
                <MorphingDialogDescription disableLayoutAnimation>
                    <Suspense
                        fallback={
                            <div className="flex h-full items-center justify-center py-8 text-muted-foreground">
                                <Loader2 className="size-5 animate-spin" />
                            </div>
                        }
                    >
                        <ChannelForm />
                    </Suspense>
                </MorphingDialogDescription>
            </div>
        </PageActions>
    );
}

// Channel 渲染渠道列表正文; 顶部 Tab 在"渠道列表"与"审核队列"(P1)之间切换。
// 审核队列自带状态筛选与审批动作, 不进虚拟滚动; 两个视图都撑满剩余高度, 切换不改外层布局。
export function Channel() {
    const tReview = useTranslations('channel.review');
    const tBreaker = useTranslations('channel.batchBreaker');
    const qc = useQueryClient();
    // 审核队列仅管理员可见: 渠道商只在卡片查看审核状态(与审核意见), 不进队列、无任何审核功能。
    const { role } = useAuth();
    const isAdmin = role === 'admin';
    const [view, setView] = useState<'channels' | 'review'>('channels');
    const [resettingAll, setResettingAll] = useState(false);
    const { data: statsData, isError: statsError, refetch: refetchStats, isRefetching: statsRefetching } = useChannelStats();
    const searchTerm = usePageActionsStore((state) => state.searchTerms.channel || '');
    const layout = usePageActionsStore((state) => state.layouts.channel || 'grid');
    const sortOrder = usePageActionsStore((state) => state.sortOrders.channel === 'desc' ? 'desc' : 'asc');
    const filter = usePageActionsStore((state) => state.channelFilter);
    const setFilter = usePageActionsStore((state) => state.setChannelFilter);

    const brokenChannels = useMemo(
        () => (statsData ?? []).filter(isChannelBroken),
        [statsData]
    );

    // 先按搜索词和启用状态过滤, 再按名称排序
    const visibleChannels = useMemo(() => {
        const term = searchTerm.toLowerCase().trim();
        const matched = (statsData ?? []).filter((channel) => {
            if (term && !channel.channel_name.toLowerCase().includes(term)) return false;
            if (filter === 'enabled') return channel.enabled;
            if (filter === 'disabled') return !channel.enabled;
            if (filter === 'broken') return isChannelBroken(channel);
            return true;
        });

        return matched.sort((a, b) =>
            sortOrder === 'asc'
                ? a.channel_name.localeCompare(b.channel_name)
                : b.channel_name.localeCompare(a.channel_name)
        );
    }, [statsData, searchTerm, filter, sortOrder]);

    const handleResetAllBroken = async () => {
        if (brokenChannels.length === 0 || resettingAll) return;
        setResettingAll(true);
        try {
            let count = 0;
            for (const ch of brokenChannels) {
                if (isBroken(ch.disabledUntil)) {
                    await resetChannelBreaker({ id: ch.channel_id, channel: true });
                }
                const keyNames = ch.broken_key_names ?? [];
                const modelNames = ch.models.filter((m) => isBroken(m.disabledUntil)).map((m) => m.model_name);
                if (keyNames.length > 0 || modelNames.length > 0) {
                    await resetChannelBreaker({ id: ch.channel_id, key_names: keyNames, model_names: modelNames });
                }
                count++;
            }
            await qc.invalidateQueries({ queryKey: ['channels'] });
            toast.success(tBreaker('resetSuccess', { count }));
            if (filter === 'broken') setFilter('all');
        } catch (err) {
            toast.error(err instanceof Error ? err.message : String(err));
        } finally {
            setResettingAll(false);
        }
    };

    // Tab 条: 两态分段按钮, 与统计排序切换同一交互语义(aria-pressed + 高亮态)。
    const tabs: { key: 'channels' | 'review'; label: string; icon: React.ReactNode }[] = [
        { key: 'channels', label: tReview('tabChannels'), icon: <LayoutGrid className="size-3.5" /> },
        ...(isAdmin ? [{ key: 'review' as const, label: tReview('tabReview'), icon: <ShieldCheck className="size-3.5" /> }] : []),
    ];

    return (
        <div className="flex h-full min-h-0 flex-col gap-3">
            <div className="flex shrink-0 flex-wrap items-center gap-1">
                {tabs.map(({ key, label, icon }) => (
                    <button
                        key={key}
                        type="button"
                        onClick={() => setView(key)}
                        aria-pressed={view === key}
                        className={`flex min-h-8 items-center gap-1.5 rounded-xl px-3 text-xs transition-colors ${
                            view === key
                                ? 'bg-muted font-medium text-foreground'
                                : 'text-muted-foreground/60 hover:text-muted-foreground'}`}
                    >
                        {icon}
                        {label}
                    </button>
                ))}
                {/* 独立导入入口: 摆在 Tab 条右侧, 与"渠道列表/审核队列"同一视觉层级。
                    放这里是因为它是跨渠道的操作 —— 放进某张渠道卡片, 会被误读成"这个账号属于那张卡片"。
                    渠道列表本身来自 statsData, 直接拿来当目标渠道下拉的数据源, 不必另发一次请求。 */}
                <div className="ml-auto flex flex-wrap items-center gap-1.5">
                    {brokenChannels.length > 0 && (
                        <>
                            <Button
                                type="button"
                                size="sm"
                                variant={filter === 'broken' ? 'destructive' : 'outline'}
                                onClick={() => setFilter(filter === 'broken' ? 'all' : 'broken')}
                                className="h-8 rounded-xl px-2.5 text-xs gap-1 border-destructive/30 text-destructive hover:bg-destructive/10"
                            >
                                <AlertTriangle className="size-3.5" />
                                {tBreaker('brokenCount', { count: brokenChannels.length })}
                            </Button>
                            <Button
                                type="button"
                                size="sm"
                                variant="destructive"
                                disabled={resettingAll}
                                onClick={() => void handleResetAllBroken()}
                                className="h-8 rounded-xl px-2.5 text-xs gap-1"
                            >
                                {resettingAll ? <Loader2 className="size-3.5 animate-spin" /> : <RotateCcw className="size-3.5" />}
                                {tBreaker('resetAll')}
                            </Button>
                        </>
                    )}
                    <AccountImport
                        channels={(statsData ?? []).map((item) => ({ id: item.channel_id, name: item.channel_name }))}
                        onImported={() => void refetchStats()}
                    />
                    <AccountImportBatch
                        channels={(statsData ?? []).map((item) => ({ id: item.channel_id, name: item.channel_name }))}
                        onImported={() => void refetchStats()}
                    />
                </div>
            </div>
            {view === 'review' && isAdmin ? (
                <Suspense
                    fallback={
                        <div className="flex h-full items-center justify-center py-8 text-muted-foreground">
                            <Loader2 className="size-5 animate-spin" />
                        </div>
                    }
                >
                    <ChannelReviewQueue />
                </Suspense>
            ) : statsError ? (
                // 失败时 statsData 是 undefined, 列表会变空, 而 VirtualizedGrid 在 rowCount === 0
                // 时直接返回 null —— 整页纯空白, 用户会以为"渠道全丢了"。
                <ListErrorState onRetry={() => void refetchStats()} retrying={statsRefetching} />
            ) : (
                <VirtualizedGrid
                    items={visibleChannels}
                    layout={layout}
                    columns={{ default: 1, sm: 2, md: 2, lg: 3, xl: 4, '2xl': 5 }}
                    estimateItemHeight={232}
                    getItemKey={(channel) => `channel-${channel.channel_id}`}
                    renderItem={(channel) => (
                        <Card channel={channel} />
                    )}
                />
            )}
        </div>
    );
}

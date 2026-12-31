import {
    MorphingDialog,
    MorphingDialogTrigger,
    MorphingDialogContainer,
    MorphingDialogContent,
    MorphingDialogDescription,
} from '@/components/ui/morphing-dialog';
import { lazy, Suspense, useState } from 'react';
import { motion } from 'motion/react';
import { CheckCircle2, DollarSign, Layers, Loader2, MessageSquare, XCircle } from 'lucide-react';
import { type ChannelStatsFormatted, useEnableChannel } from '@/api/channel';
import type { ChannelGroup } from '@/api/channel-group';
import { ReviewBadge } from './ReviewBadge';
import { TrustBadge } from './QualityBadge';
import { usePageActionsStore } from '@/components/common/PageActions';
import { ChannelPauseBadge } from './PauseBadge';
import { isBroken } from './breaker';
import { SHELL_HEIGHT } from './layout';
import { useTranslations } from 'use-intl';
import { Tooltip, TooltipTrigger, TooltipContent } from '@/components/ui/tooltip';
import { Switch } from '@/components/ui/switch';
import { toast } from 'sonner';

const ChannelStats = lazy(() => import('./Stats').then((m) => ({ default: m.ChannelStats })));
const ChannelForm = lazy(() => import('./Form').then((m) => ({ default: m.ChannelForm })));

// Card 展示单个渠道的概览; 名称, 启停与统计都在同一条统计查询里, 整份配置只在点开编辑时另取。
export function Card({
    channel,
    channelGroups,
    onSelectGroup,
}: {
    channel: ChannelStatsFormatted;
    channelGroups?: ChannelGroup[];
    onSelectGroup?: (groupId: number) => void;
}) {
    const t = useTranslations('channel.card');
    // 布局是渠道页共享的视图选项, 直接取用而不由列表层层传入。
    const layout = usePageActionsStore((state) => state.layouts.channel || 'grid');
    const enableChannel = useEnableChannel();
    // 弹窗默认展示统计, 编辑入口在统计视图的头部; 关闭后下次打开仍回到统计, 故点卡片时复位。
    const [openInEditing, setOpenInEditing] = useState(false);
    const metrics = channel.formatted;

    // 列表布局的统计项, 缺少 unit 时只显示数值
    const listMetrics: { icon: React.ReactNode; label: string; value: string | number; unit?: string }[] = [
        { icon: <MessageSquare className="size-4 shrink-0 text-primary" />, label: t('requestCount'), value: metrics.request_count.formatted.value, unit: metrics.request_count.formatted.unit },
        { icon: <Layers className="size-4 shrink-0 text-primary" />, label: t('model'), value: channel.models.length },
        { icon: <CheckCircle2 className="size-4 shrink-0 text-emerald-500" />, label: t('successRequests'), value: metrics.request_success.formatted.value },
        { icon: <XCircle className="size-4 shrink-0 text-destructive" />, label: t('failedRequests'), value: metrics.request_failed.formatted.value },
        { icon: <DollarSign className="size-4 shrink-0 text-primary" />, label: t('totalCost'), value: metrics.total_cost.formatted.value, unit: metrics.total_cost.formatted.unit },
    ];

    // 网格布局的统计项
    const gridMetrics = [
        { icon: <MessageSquare className="size-4 shrink-0 text-primary" />, label: t('requestCount'), metric: metrics.request_count },
        { icon: <DollarSign className="size-4 shrink-0 text-primary" />, label: t('totalCost'), metric: metrics.total_cost },
    ];

    const handleEnableChange = (checked: boolean) => {
        enableChannel.mutate(
            { id: channel.channel_id, enabled: checked },
            {
                onSuccess: () => {
                    toast.success(checked ? t('toast.enabled') : t('toast.disabled'));
                },
                onError: (error) => {
                    toast.error(error.message);
                },
            }
        );
    };

    return (
        <MorphingDialog>
            <MorphingDialogTrigger className="w-full">
                <article
                    onClickCapture={() => setOpenInEditing(false)}
                    className="workspace-card flex flex-col gap-4 rounded-3xl border border-border bg-card text-card-foreground p-4"
                >
                    <header className="flex items-center justify-between gap-2">
                        <Tooltip>
                            <TooltipTrigger asChild>
                                <h3 className="text-lg font-bold truncate min-w-0">{channel.channel_name}</h3>
                            </TooltipTrigger>
                            <TooltipContent key={channel.channel_name} side="top" sideOffset={10} align="center">
                                {channel.channel_name}
                            </TooltipContent>
                        </Tooltip>
                        {/* 审核状态徽章(P1) + 观察期徽章(P2): 两个状态机正交, 必须并列展示 ——
                            已过审但仍在观察期的渠道既不是"待审"也不是"已转正", 合并成一个徽章会丢失信息。
                            观察期徽章只在未转正时出现, 转正后不再占位(避免每张卡片都挂一个"已转正"噪音)。 */}
                        <span className="inline-flex shrink-0 items-center gap-1" title={channel.review_note || undefined}>
                            <ReviewBadge status={channel.review_status} />
                            {channel.trust_level && channel.trust_level !== 'trusted' && (
                                <TrustBadge level={channel.trust_level} />
                            )}
                            {(channel.max_concurrency ?? 0) > 0 && (
                                <span className="rounded-md border border-border/80 bg-muted/60 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-muted-foreground">
                                    {t('maxConcurrencyBadge', { count: channel.max_concurrency! })}
                                </span>
                            )}
                        </span>
                        <div className="flex shrink-0 items-center gap-1">
                            <Switch
                                checked={channel.enabled}
                                onCheckedChange={handleEnableChange}
                                disabled={enableChannel.isPending}
                                onClick={(e) => e.stopPropagation()}
                            />
                        </div>
                    </header>

                    {/* 额度暂停只在这条渠道真的被暂停时出现; 列表卡片不放说明文字, 说明走 title 提示,
                        详情弹窗里才有整行解释。 */}
                    <ChannelPauseBadge channel={channel} />
                    {channelGroups && (channel.channel_group_ids?.length ?? 0) > 0 && (
                        <div className="flex flex-wrap items-center gap-1">
                            {(channel.channel_group_ids ?? []).map((gid) => {
                                const group = channelGroups.find((g) => g.id === gid);
                                if (!group) return null;
                                return (
                                    <button
                                        key={gid}
                                        type="button"
                                        onClick={(e) => {
                                            e.stopPropagation();
                                            onSelectGroup?.(gid);
                                        }}
                                        className="inline-flex items-center gap-1 rounded-full border border-border/70 bg-muted/50 px-2 py-0.5 text-[10px] font-medium text-muted-foreground hover:border-primary/40 hover:text-foreground transition-colors"
                                    >
                                        <span
                                            className="size-1.5 rounded-full shrink-0"
                                            style={{ backgroundColor: group.color || '#3b82f6' }}
                                        />
                                        {group.name}
                                    </button>
                                );
                            })}
                        </div>
                    )}
                    {((channel.broken_key_names?.length ?? 0) > 0 || channel.models.some((m) => isBroken(m.disabledUntil))) && (
                        <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-destructive/30 bg-destructive/10 px-2.5 py-1 text-[11px] font-medium text-destructive">
                            {(channel.broken_key_names?.length ?? 0) > 0 && (
                                <span>{t('brokenKeysSummary', { keys: channel.broken_key_names!.join(', ') })}</span>
                            )}
                            {channel.models.some((m) => isBroken(m.disabledUntil)) && (
                                <span>{t('brokenModelsSummary', { count: channel.models.filter((m) => isBroken(m.disabledUntil)).length })}</span>
                            )}
                        </div>
                    )}

                    {layout === 'list' ? (
                        <dl className="grid grid-cols-2 gap-2 lg:grid-cols-5">
                            {listMetrics.map(({ icon, label, value, unit }) => (
                                <div key={label} className="rounded-2xl border border-border/70 bg-background/80 p-2">
                                    <dt className="mb-1 flex items-center gap-1.5 text-xs text-muted-foreground">
                                        {icon}
                                        <span className="truncate">{label}</span>
                                    </dt>
                                    <dd className="text-right text-xl font-bold">
                                        {value}
                                        {unit && <span className="ml-1 text-xs font-normal text-muted-foreground">{unit}</span>}
                                    </dd>
                                </div>
                            ))}
                        </dl>
                    ) : (
                        <dl className="grid grid-cols-1 gap-3">
                            {gridMetrics.map(({ icon, label, metric }) => (
                                <div key={label} className="rounded-2xl border border-border/70 bg-background/80 p-2">
                                    <dt className="flex items-center gap-1.5 text-xs text-muted-foreground">
                                        {icon}
                                        <span className="truncate">{label}</span>
                                    </dt>
                                    <dd className="mt-1 text-right text-xl font-bold">
                                        {metric.formatted.value}
                                        <span className="ml-1 text-xs font-normal text-muted-foreground">{metric.formatted.unit}</span>
                                    </dd>
                                </div>
                            ))}
                        </dl>
                    )}

                </article>
            </MorphingDialogTrigger>

            <MorphingDialogContainer>
                <MorphingDialogContent
                    dismissOnClickOutside={!openInEditing}
                    // 移动端用 dvh 卡住整体高度并允许内部滚动: 100vh 不会随浏览器工具栏收缩,
                    // 手机上弹窗底部会落到可视区之外, 表现为拉不到底。
                    // 移动端/平板不能只靠 morph 动画与 dvh 决定尺寸: 动画中断或 dvh 失效时弹窗会塌成触发块大小(条状)。
                    // min-h 用固定 rem 兜底保证可读, 宽度按断点自适应, 内部滚动处理超高内容。
                    className="relative flex h-fit min-h-[min(20rem,calc(100dvh-3rem))] max-h-[calc(100dvh-1rem)] w-full flex-col overflow-y-auto overscroll-contain rounded-3xl bg-card p-4 text-card-foreground md:max-w-3xl lg:max-w-4xl"
                >
                    {/* 高度取与表单同一的 SHELL_HEIGHT 阶梯: 常态固定 rem(统计/编辑切换不缩放),
                        矮屏按 100dvh 夹住 —— 否则固定高度撑破外层 max-h, overflow-hidden 把底部按钮裁出可视区。
                        这里不能再加 flex-1: flex-basis:0 在纵轴会盖过 height, 容器塌成 0 后被外层 min-h 撑成 320px,
                        表单按 464px 渲染, 底部按钮被 overflow-hidden 裁掉且无处可滚(弹窗"锁死")。
                        统计与编辑互斥渲染, 每个分支各自包裹 Suspense, 避免懒加载挂起中断退场造成两视图重叠。 */}
                    <MorphingDialogDescription
                        disableLayoutAnimation
                        className={`relative ${SHELL_HEIGHT} min-h-0 overflow-hidden`}
                    >
                        {openInEditing ? (
                            <motion.div
                                key="form"
                                initial={{ opacity: 0, x: 16 }}
                                animate={{ opacity: 1, x: 0 }}
                                transition={{ duration: 0.14, ease: 'easeOut' }}
                                className="h-full w-full"
                            >
                                <Suspense
                                    fallback={
                                        <div className="flex h-full items-center justify-center text-muted-foreground">
                                            <Loader2 className="size-5 animate-spin" />
                                        </div>
                                    }
                                >
                                    <ChannelForm
                                        channelId={channel.channel_id}
                                        onBack={() => setOpenInEditing(false)}
                                    />
                                </Suspense>
                            </motion.div>
                        ) : (
                            <motion.div
                                key="stats"
                                initial={{ opacity: 0, x: -16 }}
                                animate={{ opacity: 1, x: 0 }}
                                transition={{ duration: 0.14, ease: 'easeOut' }}
                                className="h-full w-full overflow-y-auto overscroll-contain"
                            >
                                <Suspense
                                    fallback={
                                        <div className="flex h-full items-center justify-center text-muted-foreground">
                                            <Loader2 className="size-5 animate-spin" />
                                        </div>
                                    }
                                >
                                    <ChannelStats
                                        channel={channel}
                                        onEdit={() => setOpenInEditing(true)}
                                    />
                                </Suspense>
                            </motion.div>
                        )}
                    </MorphingDialogDescription>
                </MorphingDialogContent>
            </MorphingDialogContainer>
        </MorphingDialog>
    );
}

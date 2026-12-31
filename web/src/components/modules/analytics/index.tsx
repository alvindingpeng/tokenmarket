import { useState, type ReactNode } from 'react';
import { useTranslations } from 'use-intl';
import { BarChart3, Calendar, Globe, Loader2, RefreshCw, Timer, TrendingUp, TriangleAlert } from 'lucide-react';
import { Bar, BarChart, CartesianGrid, Cell, Legend, Line, LineChart, Pie, PieChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import { Button } from '@/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import {
    useUserStatsModels,
    useUserStatsOverview,
    useUserStatsTrend,
    useUserStatsLatency,
} from '@/api/user-stats';
import { useChannelGroupAnalytics } from '@/api/channel-group';
import { useAuth } from '@/api/user';
import { formatAmount, formatTokenCount } from '@/lib/format';
import { customDateRange, effectiveGranularity, formatDate, getDateRange, isValidDateRange, PRESETS, rangeSpanDays, type Preset } from './dates';
// 展示口径的纯函数单独成文件: 组件文件只导出组件才能保住 Fast Refresh,
// 而这些规则正是最该被单测钉死的部分。
import { buildTrendChartData, hasSuccessSamples, isCoverageLimited, summarizeCacheHitRate, summarizeSuccess } from './success';
import { modelCoverageOf } from './modelCoverage';
import { formatOffset, hourTickLabel, timezoneNotice } from './timezone';

// PanelQuery 区块只依赖查询的这三个字段: 加载/失败/重试彼此独立, 谁慢谁转圈, 谁错谁重试。
type PanelQuery = {
    isPending: boolean;
    isError: boolean;
    refetch: () => unknown;
};

// PanelBody 给每个区块套统一的「加载中 / 失败+重试 / 空态 / 内容」四态外壳。
// 失败必须显式报错并给重试入口: 用零值兜底会把「没取到」伪装成「真没有」,
// 用户会把假零当真实统计看。空态同理 —— 空列表是数据, 报错不是。
function PanelBody({ query, empty, emptyText, children }: { query: PanelQuery; empty?: boolean; emptyText?: string; children: ReactNode }) {
    const t = useTranslations('analytics');
    if (query.isError) {
        return (
            <div role="alert" className="flex h-40 flex-col items-center justify-center gap-2 text-muted-foreground">
                <p>{t('error')}</p>
                <Button variant="outline" size="sm" className="rounded-xl" onClick={() => void query.refetch()}>
                    <RefreshCw className="size-4" aria-hidden="true" />
                    {t('retry')}
                </Button>
            </div>
        );
    }
    if (query.isPending) {
        return (
            <div className="flex h-40 items-center justify-center gap-2 text-muted-foreground">
                <Loader2 className="size-5 animate-spin" aria-hidden="true" />
                {t('loading')}
            </div>
        );
    }
    if (empty) {
        // emptyText 用于语义不同的空态(例如"没有延迟样本"不等于"该区间没有调用"),
        // 复用同一句会把两种完全不同的情况说成同一件事。
        return <div className="flex h-40 items-center justify-center text-muted-foreground">{emptyText ?? t('empty')}</div>;
    }
    return <>{children}</>;
}

const COLORS = ['#3b82f6', '#10b981', '#f59e0b', '#ef4444', '#8b5cf6', '#ec4899', '#06b6d4', '#84cc16', '#f97316', '#6366f1', '#64748b'];

// chartTooltipStyle 图表浮层跟随卡片配色。
const chartTooltipStyle = {
    backgroundColor: 'hsl(var(--card))',
    border: '1px solid hsl(var(--border))',
    borderRadius: '8px',
};

// formatLatency 毫秒转人读格式; 无样本时显示 "-" 而不是 0ms,
// 因为 0ms 会被读成"极快", 而实际是"没有数据"。
function formatLatency(ms: number): string {
    if (!Number.isFinite(ms) || ms <= 0) return '-';
    if (ms < 1000) return ms.toFixed(0) + ' ms';
    return (ms / 1000).toFixed(2) + ' s';
}

// AnalyticsPage 用户调用统计分析页面。
// 概览/趋势/模型三个区块各自持有查询与四态: 一个请求慢或挂了不拖住整页,
// 更不会把失败渲染成全零的「正常统计」。
// initialPreset 只为测试可复现: 页面默认是"今天"(单日区间内不可能出现覆盖缺口),
// 而覆盖边界的用户可见行为正是"选了 30 天但拆分只覆盖末尾几天"。
// 没有日期输入控件, SSR 也就没法通过交互切到多日范围 —— 于是给一个可选初值来渲染那个真实场景。
// 页面里的调用处不传它, 线上行为与修前完全一致(默认值就是原来的 useState 初值)。
export function AnalyticsPage({ initialPreset = 'today' }: { initialPreset?: Preset } = {}) {
    const t = useTranslations('analytics');
    // 默认"今天 + 按小时": 用户打开统计页想看的是"刚才到现在发生了什么", 30 天按天是次选动作。
    const [preset, setPreset] = useState<Preset>(initialPreset);
    const [granularity, setGranularity] = useState<'hour' | 'day' | 'week' | 'month'>('hour');

    // 自定义区间: 输入框里的值与**已生效**的区间是两个变量。
    // 用户改完一半(先清掉起始日再填)的中间态不能直接拿去查 —— 那会把"2026-01-01 → 空"这种
    // 半成品变成一次全量查询, 用户看到的数字与他以为的区间对不上。只有校验通过才推进生效区间,
    // 未通过的输入留在框里并给出提示, 不替用户改值(不自动交换起止、不悄悄回落成最近 30 天)。
    // 初值用惰性初始化函数: 只在首次挂载算一次。写在表达式里的话每次渲染都会算一个新的"今天",
    // 而 useState 只认第一次的值 —— 白白算一遍, 还会让"跨午夜时初值该不该变"这个已定结论看起来像活的。
    const [customStart, setCustomStart] = useState<string>(() => formatDate(new Date()));
    const [customEnd, setCustomEnd] = useState<string>(() => formatDate(new Date()));
    const [appliedCustom, setAppliedCustom] = useState<{ start: string; end: string }>(() => {
        const day = formatDate(new Date());
        return { start: day, end: day };
    });
    // 起始/结束两边都可能先填好一边, 因此两个输入框共用同一条校验: 任一变化都重新判一次。
    const customInputValid = isValidDateRange(customStart, customEnd);

    // 今天=小时, 近7/30天=按天: 周与月桶在单日区间只会产出空桶, 切范围时把粒度带到位, 省一次"图是空的"困惑。
    // 自定义区间的跨度只有用户填了才知道, 所以规则(single-day keeps hour, multi-day demotes hour)抽到 dates.ts 单测钉死。
    // 局部变量不能叫 effectiveGranularity: 会遮蔽同名的导入函数。
    const spanDays = preset === 'custom' ? rangeSpanDays(appliedCustom.start, appliedCustom.end) : 0;
    const granularityForQuery = effectiveGranularity(preset, granularity, spanDays);

    const dateRange = preset === 'custom'
        ? customDateRange(appliedCustom.start, appliedCustom.end)
        : getDateRange(preset);
    const overview = useUserStatsOverview(dateRange);
    const trend = useUserStatsTrend({ ...dateRange, granularity: granularityForQuery });
    const models = useUserStatsModels(dateRange);
    const latency = useUserStatsLatency(dateRange);
    const { role } = useAuth();
    const canViewChannelGroups = role === 'admin' || role === 'reseller';
    const cgAnalytics = useChannelGroupAnalytics(
        {
            start_date: dateRange.start_date?.slice(0, 10),
            end_date: dateRange.end_date?.slice(0, 10),
        },
        canViewChannelGroups
    );

    const trendData = trend.data ?? [];
    const modelRows = models.data ?? [];
    const trendChartData = buildTrendChartData(trendData);
    const trendHasSuccessSamples = hasSuccessSamples(trendData);

    // 成功率与样本量成对出现在界面里: 只有百分比没有样本量, 用户无法判断这个数字值不值得信。
    const success = overview.data ? summarizeSuccess(overview.data) : null;
    // 缓存命中率同理: 无词元样本时后端给的是哨兵 0, 界面显示 "—" 而非 0.0%(判据与哨兵值都在 success.ts)。
    const cacheHitRate = overview.data ? summarizeCacheHitRate(overview.data) : null;

    // 调用日志留存 7 天时选"最近 30 天": 覆盖起点会晚于查询起点, 必须把这段差异讲出来。
    const coverageLimited = overview.data
        ? isCoverageLimited(overview.data.request_coverage_start, dateRange.start_date)
        : false;

    // 按模型拆分能活过明细留存期, 但活得比"总额"晚: 早于这条边界的日子只有总额、拆不出模型。
    // 必须如实说明边界 —— 把那段缺失画成 0 用量, 用户会以为那段时间真的没用过任何模型。
    const modelCoverage = modelCoverageOf(overview.data, dateRange.start_date);

    // 时区口径: 区间边界按"窗口时区"算, 日/周/月分组与留存按"日历时区"算。
    // 两者偏移相同时用户看不到任何差别(绝大多数人), 也就不该看到任何提示。
    // 只在真的错开时说明一行, 并讲清这是刻意的(汇总按服务器自然日固化), 不暗示它是缺陷。
    const tzNotice = timezoneNotice(overview.data);

    // 模型分布前 10 + 其他聚合
    const topModels = modelRows.slice(0, 10);
    const otherModels = modelRows.slice(10);
    const otherCost = otherModels.reduce((sum, m) => sum + m.cost, 0);
    const otherRequests = otherModels.reduce((sum, m) => sum + m.requests, 0);
    const modelData = topModels.map((m) => ({ name: m.model_name, value: m.cost }));
    if (otherCost > 0) {
        modelData.push({ name: t('model.other'), value: otherCost });
    }

    return (
        <div data-testid="analytics-scroll" className="flex h-full min-h-0 flex-col gap-3 overflow-y-auto overflow-x-hidden overscroll-contain pr-1 md:pb-4">
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
                <h2 className="flex items-center gap-2 text-lg font-bold">
                    <BarChart3 className="size-5" />
                    {t('title')}
                </h2>
                <div className="flex flex-wrap items-center gap-2">
                    <Select value={preset} onValueChange={(v) => setPreset(v as Preset)}>
                        <SelectTrigger className="w-32 rounded-xl">
                            <Calendar className="mr-1 size-4" />
                            <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                            {PRESETS.map((p) => (
                                <SelectItem key={p} value={p}>{t(`range.${p}`)}</SelectItem>
                            ))}
                        </SelectContent>
                    </Select>
                    {/* 自定义区间: 两个 date 输入 + 就地校验。用原生 date input 而不是 Popover+Calendar,
                        因为这里要的是"键盘能直接敲、能粘贴、移动端有原生滚轮"的区间输入, 而日历面板选区间
                        在 320px 宽下会挤成两屏。输入非法时不发查询: 只提示, 不替用户改值。 */}
                    {preset === 'custom' && (
                        <div className="flex flex-wrap items-center gap-2" data-testid="custom-range">
                            <input
                                type="date"
                                aria-label={t('custom.start')}
                                value={customStart}
                                onChange={(e) => {
                                    const next = e.target.value;
                                    setCustomStart(next);
                                    // 只有校验通过才推进生效区间; 否则保持上一次的有效区间不动。
                                    if (isValidDateRange(next, customEnd)) setAppliedCustom({ start: next, end: customEnd });
                                }}
                                className="h-9 rounded-xl border border-border bg-muted/20 px-2 text-sm text-foreground"
                            />
                            <span className="text-xs text-muted-foreground">~</span>
                            <input
                                type="date"
                                aria-label={t('custom.end')}
                                value={customEnd}
                                onChange={(e) => {
                                    const next = e.target.value;
                                    setCustomEnd(next);
                                    if (isValidDateRange(customStart, next)) setAppliedCustom({ start: customStart, end: next });
                                }}
                                className="h-9 rounded-xl border border-border bg-muted/20 px-2 text-sm text-foreground"
                            />
                            {/* 校验失败时把原因写出来: 光把输入框标红, 用户不知道是"起点晚于终点"还是"格式不对"。 */}
                            {!customInputValid && (
                                <span role="alert" className="text-xs text-destructive" data-testid="custom-range-invalid">
                                    {t('custom.invalid')}
                                </span>
                            )}
                        </div>
                    )}
                    {/* 今天按小时是既定组合, 粒度选择仅在多日范围有意义, 遂在此禁用整组切换。
                        自定义单日区间与今天同义, 也一样禁用 —— 但它的跨度是运行时才知的, 所以判据用 spanDays。 */}
                    <Select value={granularityForQuery} onValueChange={(v) => setGranularity(v as typeof granularity)} disabled={preset === 'today' || (preset === 'custom' && spanDays <= 1)}>
                        <SelectTrigger className="w-28 rounded-xl"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="hour">{t('granularity.hour')}</SelectItem>
                            <SelectItem value="day">{t('granularity.day')}</SelectItem>
                            <SelectItem value="week">{t('granularity.week')}</SelectItem>
                            <SelectItem value="month">{t('granularity.month')}</SelectItem>
                        </SelectContent>
                    </Select>
                </div>
            </div>

            {/* 时区口径说明: 只陈述事实(边界按哪个时区、分组按哪个时区), 并说明这种分工是刻意的。
                只在两个时区当前偏移不同时出现 —— 挂钟一致时多一行说明只是噪声。 */}
            {tzNotice.kind === 'calendar' && (
                <div className="flex shrink-0 items-start gap-1 text-xs text-muted-foreground" data-testid="timezone-notice">
                    <Globe className="mt-px size-3 shrink-0" aria-hidden="true" />
                    <span>
                        {t('timezone.calendarNotice', {
                            window: formatOffset(overview.data?.stats_timezone_offset_minutes ?? 0) + ' ' + tzNotice.windowTimezone,
                            calendar: formatOffset(overview.data?.stats_calendar_timezone_offset_minutes ?? 0) + ' ' + tzNotice.calendarTimezone,
                        })}
                    </span>
                </div>
            )}

            {/* 概览卡片: 数值是查询给的真值 —— 零就是零; 加载/失败由 PanelBody 显式区分 */}
            <PanelBody query={overview}>
                {overview.data && (
                    <div className="grid shrink-0 grid-cols-2 gap-2 md:grid-cols-4">
                        <div className="rounded-3xl border border-border bg-card px-4 py-3">
                            <div className="text-xs text-muted-foreground">{t('card.requests')}</div>
                            <div className="mt-1 text-2xl font-semibold tabular-nums">{overview.data.total_requests.toLocaleString()}</div>
                            {/* 这一格是计费口径(只含产生用量的调用), 与右侧成功率的请求口径天然不相等。
                                不写清楚的话, 用户会拿它去除成功率样本量, 得出"少了三分之一"的错误结论。 */}
                            <div className="mt-0.5 text-xs text-muted-foreground" data-testid="requests-scope">
                                {t('card.requestsHint')}
                            </div>
                        </div>
                        <div className="rounded-3xl border border-border bg-card px-4 py-3">
                            <div className="text-xs text-muted-foreground">{t('card.successRate')}</div>
                            <div className="mt-1 text-2xl font-semibold tabular-nums" data-testid="success-rate">
                                {success?.value}
                            </div>
                            {/* 小字解释这个百分比是怎么来的: 分子分母与成功率同口径, 数字之间不会打架。 */}
                            {success && (
                                <div className="mt-0.5 text-xs text-muted-foreground" data-testid="success-sample">
                                    {success.attempts > 0
                                        ? t('card.successSample', {
                                            success: overview.data.request_success.toLocaleString(),
                                            failed: overview.data.request_failed.toLocaleString(),
                                        })
                                        : t('card.successNoSamples', { days: overview.data.request_retention_days })}
                                    {overview.data.request_canceled > 0 && (
                                        <span className="ml-1">
                                            {t('card.successCanceled', { canceled: overview.data.request_canceled.toLocaleString() })}
                                        </span>
                                    )}
                                </div>
                            )}
                            {/* 覆盖不全时说清楚"只覆盖到哪天、为什么": 绝不把末尾几天的样本包装成整个区间。
                                isCoverageLimited 已排掉"空串(区间内没日志)"和"区间本就完整"两种情况。 */}
                            {coverageLimited && (
                                <div className="mt-0.5 flex items-start gap-1 text-xs text-amber-600 dark:text-amber-500" data-testid="success-coverage">
                                    <TriangleAlert className="mt-px size-3 shrink-0" aria-hidden="true" />
                                    <span>
                                        {t('card.successCoverage', {
                                            start: overview.data.request_coverage_start,
                                            days: overview.data.request_retention_days,
                                        })}
                                    </span>
                                </div>
                            )}
                        </div>
                        <div className="rounded-3xl border border-border bg-card px-4 py-3">
                            <div className="text-xs text-muted-foreground">{t('card.cost')}</div>
                            <div className="mt-1 text-2xl font-semibold tabular-nums">{formatAmount(overview.data.total_cost)}</div>
                        </div>
                        <div className="rounded-3xl border border-border bg-card px-4 py-3">
                            <div className="text-xs text-muted-foreground">{t('card.tokens')}</div>
                            <div className="mt-1 text-2xl font-semibold tabular-nums">{formatTokenCount(overview.data.total_tokens)}</div>
                        </div>
                        <div className="rounded-3xl border border-border bg-card px-4 py-3">
                            <div className="text-xs text-muted-foreground">{t('card.cacheHitRate')}</div>
                            <div className="mt-1 text-2xl font-semibold tabular-nums" data-testid="cache-hit-rate">
                                {cacheHitRate}
                            </div>
                        </div>
                    </div>
                )}
            </PanelBody>

            {/* 词元构成: 四项之和等于总数, 让用户看清花费在输入、输出还是缓存上。
                缓存命中的读取通常远低于按量输入价, 不拆开就完全看不见省在哪。 */}
            {overview.data && (
                <div className="shrink-0 rounded-3xl border border-border bg-card p-4" data-testid="token-breakdown">
                    <h3 className="mb-3 text-sm font-medium">{t('tokenBreakdown.title')}</h3>
                    <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
                        <div>
                            <div className="text-xs text-muted-foreground">{t('tokenBreakdown.input')}</div>
                            <div className="mt-1 text-lg font-semibold tabular-nums">{formatTokenCount(overview.data.input_tokens)}</div>
                        </div>
                        <div>
                            <div className="text-xs text-muted-foreground">{t('tokenBreakdown.output')}</div>
                            <div className="mt-1 text-lg font-semibold tabular-nums">{formatTokenCount(overview.data.output_tokens)}</div>
                        </div>
                        <div>
                            <div className="text-xs text-muted-foreground">{t('tokenBreakdown.cacheRead')}</div>
                            <div className="mt-1 text-lg font-semibold tabular-nums">{formatTokenCount(overview.data.cache_read_tokens)}</div>
                        </div>
                        <div>
                            <div className="text-xs text-muted-foreground">{t('tokenBreakdown.cacheWrite')}</div>
                            <div className="mt-1 text-lg font-semibold tabular-nums">{formatTokenCount(overview.data.cache_write_tokens)}</div>
                        </div>
                    </div>
                </div>
            )}

            {/* 趋势图 */}
            <div className="shrink-0 rounded-3xl border border-border bg-card p-4" data-testid="trend-chart">
                <h3 className="mb-3 flex items-center gap-2 text-sm font-medium">
                    <TrendingUp className="size-4" />
                    {t('chart.trend')}
                </h3>
                <PanelBody query={trend} empty={trendData.length === 0}>
                    <ResponsiveContainer width="100%" height={240}>
                        <LineChart data={trendChartData}>
                            <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" />
                            <XAxis dataKey="date" tick={{ fontSize: 12 }} stroke="hsl(var(--muted-foreground))"
                            /* 小时桶标签太长(YYYY-MM-DD HH:MM), 刻度只留 HH:MM; 悬浮提示仍走全量标签。
                               非整点偏移(+05:45)的桶会落在 :45 —— 那是真实时间点, 不抹成 :00。 */
                            tickFormatter={hourTickLabel} />
                            <YAxis yAxisId="left" tick={{ fontSize: 12 }} stroke="hsl(var(--muted-foreground))" />
                            <YAxis yAxisId="right" orientation="right" tick={{ fontSize: 12 }} stroke="hsl(var(--muted-foreground))" />
                            {/* 成功率是百分比, 必须有自己的 0-100 右轴; 和费用共轴会把它压成贴底的一条直线。 */}
                            {trendHasSuccessSamples && (
                                <YAxis yAxisId="rate" orientation="right" domain={[0, 100]} tick={{ fontSize: 12 }} stroke="hsl(var(--muted-foreground))" />
                            )}
                            <Tooltip contentStyle={chartTooltipStyle} />
                            <Legend wrapperStyle={{ fontSize: 12 }} />
                            <Line yAxisId="left" type="monotone" dataKey="requests" stroke="#3b82f6" name={t('chart.requests')} strokeWidth={2} dot={{ r: 3 }} />
                            <Line yAxisId="right" type="monotone" dataKey="cost" stroke="#10b981" name={t('chart.cost')} strokeWidth={2} dot={{ r: 3 }} />
                            {/* 虚线 + 独立右轴: 与调用量/费用区分开, 不让人误读成同一条曲线。
                                connectNulls={false}: 没有日志样本的桶在数据里是 null, 折线在此断开,
                                而不是从上一个点坠到 0 装成"成功率归零"。 */}
                            {trendHasSuccessSamples && (
                                <Line
                                    yAxisId="rate"
                                    type="monotone"
                                    dataKey="success_rate"
                                    stroke="#f59e0b"
                                    strokeDasharray="4 4"
                                    name={t('chart.successRate')}
                                    strokeWidth={2}
                                    dot={{ r: 3 }}
                                    connectNulls={false}
                                />
                            )}
                        </LineChart>
                    </ResponsiveContainer>
                </PanelBody>
            </div>

            {/* 分段成功率柱状图: 与趋势图里那条虚线折线**同一份数据、同一个口径**(success.ts 的
                buildTrendChartData), 只是换一种读法 —— 折线看"走势", 柱状看"哪几段在掉"。
                没有样本的桶在数据里是 null: recharts 直接不画那根柱, 而不是画一根 0% 的贴底柱
                (0% 会被读成"这一段全失败", 真相只是那几段已超出日志留存期)。 */}
            <div className="shrink-0 rounded-3xl border border-border bg-card p-4" data-testid="success-bar-chart">
                <h3 className="mb-1 flex items-center gap-2 text-sm font-medium">
                    <BarChart3 className="size-4" aria-hidden="true" />
                    {t('chart.successByBucket')}
                </h3>
                {/* 一句话讲清"留空 = 没样本": 否则空着的槽位会被当成渲染故障或 0 值。 */}
                <p className="mb-2 text-xs text-muted-foreground">{t('chart.successByBucketHint')}</p>
                {/* 空态文案: 概览还没回来时不能说"日志保留 0 天" —— 那是把"没取到"印成数字。
                    有概览就给出真实留存天数, 没有就用通用空态。 */}
                <PanelBody query={trend} empty={!trendHasSuccessSamples} emptyText={overview.data ? t('card.successNoSamples', { days: overview.data.request_retention_days }) : t('empty')}>
                    <ResponsiveContainer width="100%" height={200}>
                        <BarChart data={trendChartData}>
                            <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" />
                            <XAxis dataKey="date" tick={{ fontSize: 12 }} stroke="hsl(var(--muted-foreground))" tickFormatter={hourTickLabel} />
                            {/* 百分比必须锁死 0-100 的轴: 自适应轴会把 99% 与 100% 的差别放大成天壤之别。 */}
                            <YAxis domain={[0, 100]} tick={{ fontSize: 12 }} stroke="hsl(var(--muted-foreground))" />
                            <Tooltip contentStyle={chartTooltipStyle} formatter={(value) => [`${value}%`, t('chart.successRate')]} />
                            <Bar dataKey="success_rate" fill="#f59e0b" radius={[4, 4, 0, 0]} />
                        </BarChart>
                    </ResponsiveContainer>
                </PanelBody>
            </div>

            {/* 延迟指标: 数据源是调用日志(按留存期滚动删除), 与计费口径的时间覆盖不同。
                必须显式标出真实覆盖起点, 否则用户会把 7 天的延迟当成 30 天的结论。 */}
            <div className="shrink-0 rounded-3xl border border-border bg-card p-4" data-testid="latency-panel">
                <h3 className="mb-1 flex items-center gap-2 text-sm font-medium">
                    <Timer className="size-4" aria-hidden="true" />
                    {t('latency.title')}
                </h3>
                <p className="mb-3 text-xs text-muted-foreground">
                    {latency.data && latency.data.coverage_start !== ''
                        ? t('latency.coverage', { start: latency.data.coverage_start, days: latency.data.retention_days })
                        : t('latency.coverageHint', { days: latency.data?.retention_days ?? 7 })}
                </p>
                <PanelBody query={latency} empty={(latency.data?.sample_count ?? 0) === 0} emptyText={t('latency.empty')}>
                    {latency.data && (
                        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
                            <div>
                                <div className="text-xs text-muted-foreground">{t('latency.avgFirstToken')}</div>
                                <div className="mt-1 text-lg font-semibold tabular-nums">{formatLatency(latency.data.avg_first_token_ms)}</div>
                            </div>
                            <div>
                                <div className="text-xs text-muted-foreground">{t('latency.p95FirstToken')}</div>
                                <div className="mt-1 text-lg font-semibold tabular-nums">{formatLatency(latency.data.p95_first_token_ms)}</div>
                            </div>
                            <div>
                                <div className="text-xs text-muted-foreground">{t('latency.avgDuration')}</div>
                                <div className="mt-1 text-lg font-semibold tabular-nums">{formatLatency(latency.data.avg_duration_ms)}</div>
                            </div>
                            <div>
                                <div className="text-xs text-muted-foreground">{t('latency.upstreamTtfb')}</div>
                                <div className="mt-1 text-lg font-semibold tabular-nums">{formatLatency(latency.data.avg_upstream_ttfb_ms)}</div>
                            </div>
                        </div>
                    )}
                </PanelBody>
                <p className="mt-2 text-xs text-muted-foreground">{t('latency.hint')}</p>
            </div>

            {/* 模型分布 */}
            <PanelBody
                query={models}
                empty={modelRows.length === 0}
                /* 'none' 时用专门的空态文案: 这句区间里**确实有数据**, 只是拆不到模型 ——
                   套用通用的"本区间无数据"会把"拆不出来"说成"没发生过", 正好是本次要修的错。 */
                emptyText={modelCoverage.kind === 'none' ? t('model.coverageNone') : undefined}
            >
                {/* 提示与两张图包在同一个块里: PanelBody 的 children 直接进页面的 flex 列,
                    若把提示留成兄弟节点, 它会按页面级 gap 与图表拉开距离, 看起来像另一个面板。 */}
                <div className="shrink-0 space-y-2">
                    {/* 'from': 区间前段"金额有、拆不到模型"。这行只出现一次(挂在面板顶部), 不每张图各挂一处 ——
                        同一件事说两遍会让人以为有两个不同的问题。
                        文案只陈述事实(哪段没有拆分), 不补 0、不摊派, 也不暗示"补得回来"。 */}
                    {modelCoverage.kind === 'from' && (
                        <div className="flex items-start gap-1 text-xs text-amber-600 dark:text-amber-500" data-testid="model-coverage">
                            <TriangleAlert className="mt-px size-3 shrink-0" aria-hidden="true" />
                            <span>
                                {t('model.coverageFrom', { start: modelCoverage.start })}
                                {' '}
                                {t('model.coverageHint')}
                            </span>
                        </div>
                    )}
                    <div className="grid gap-2 md:grid-cols-2">
                        <div className="rounded-3xl border border-border bg-card p-4">
                            <h3 className="mb-3 text-sm font-medium">{t('chart.modelCost')}</h3>
                            <ResponsiveContainer width="100%" height={240}>
                                <PieChart>
                                    <Pie data={modelData} dataKey="value" nameKey="name" cx="50%" cy="50%" outerRadius={80}
                                        /* 金额统一 2 位小数: 默认标签印原始浮点值, 会露出 0.30000000000000004 这类尾差。 */
                                        label={({ value }) => (typeof value === 'number' ? value.toFixed(2) : '')}>
                                        {modelData.map((_, index) => (
                                            <Cell key={`cell-${index}`} fill={COLORS[index % COLORS.length]} />
                                        ))}
                                    </Pie>
                                    <Tooltip
                                        contentStyle={chartTooltipStyle}
                                        formatter={(value) => value != null ? (value as number).toFixed(2) : ''}
                                    />
                                </PieChart>
                            </ResponsiveContainer>
                        </div>

                        <div className="rounded-3xl border border-border bg-card p-4">
                            <h3 className="mb-3 text-sm font-medium">{t('chart.modelRequests')}</h3>
                            <ResponsiveContainer width="100%" height={240}>
                                <BarChart data={topModels.concat(otherModels.length > 0 ? [{ model_name: t('model.other'), requests: otherRequests, cost: 0, tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_hit_rate: 0 }] : [])}>
                                    <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" />
                                    <XAxis dataKey="model_name" tick={{ fontSize: 10 }} angle={-45} textAnchor="end" height={80} stroke="hsl(var(--muted-foreground))" />
                                    <YAxis tick={{ fontSize: 12 }} stroke="hsl(var(--muted-foreground))" />
                                    <Tooltip contentStyle={chartTooltipStyle} />
                                    <Bar dataKey="requests" fill="#3b82f6" />
                                </BarChart>
                            </ResponsiveContainer>
                        </div>
                    </div>
                </div>
            </PanelBody>

            {canViewChannelGroups && (cgAnalytics.data?.items?.length ?? 0) > 0 && (
                <div className="rounded-3xl border border-border bg-card p-4 space-y-3">
                    <h3 className="text-sm font-medium">{t('channelGroups.title')}</h3>
                    <div className="overflow-x-auto">
                        <table className="w-full text-xs">
                            <thead>
                                <tr className="border-b border-border/60 text-left text-muted-foreground">
                                    <th className="py-2 pr-3 font-medium">{t('channelGroups.name')}</th>
                                    <th className="py-2 px-2 text-right font-medium">{t('channelGroups.channels')}</th>
                                    <th className="py-2 px-2 text-right font-medium">{t('channelGroups.requests')}</th>
                                    <th className="py-2 px-2 text-right font-medium">{t('channelGroups.successRate')}</th>
                                    <th className="py-2 px-2 text-right font-medium">{t('channelGroups.tokens')}</th>
                                    <th className="py-2 px-2 text-right font-medium">{t('channelGroups.userCost')}</th>
                                    <th className="py-2 px-2 text-right font-medium">{t('channelGroups.supplyCost')}</th>
                                    <th className="py-2 pl-2 text-right font-medium">{t('channelGroups.profit')}</th>
                                </tr>
                            </thead>
                            <tbody>
                                {cgAnalytics.data!.items.map((item) => (
                                    <tr key={item.group_id} className="border-b border-border/40 last:border-0">
                                        <td className="py-2 pr-3 font-medium">
                                            <span className="inline-flex items-center gap-1.5">
                                                <span
                                                    className="size-2 rounded-full shrink-0"
                                                    style={{ backgroundColor: item.color || '#94a3b8' }}
                                                />
                                                {item.group_id === 0 ? t('channelGroups.ungrouped') : item.group_name}
                                            </span>
                                        </td>
                                        <td className="py-2 px-2 text-right tabular-nums">{item.channel_count}</td>
                                        <td className="py-2 px-2 text-right tabular-nums">{item.request_count}</td>
                                        <td className="py-2 px-2 text-right tabular-nums">
                                            {item.request_count > 0 ? `${(item.success_rate * 100).toFixed(1)}%` : '-'}
                                        </td>
                                        <td className="py-2 px-2 text-right tabular-nums">
                                            {formatTokenCount(item.input_tokens + item.output_tokens)}
                                        </td>
                                        <td className="py-2 px-2 text-right tabular-nums">{formatAmount(item.user_cost)}</td>
                                        <td className="py-2 px-2 text-right tabular-nums">{formatAmount(item.supply_cost)}</td>
                                        <td className="py-2 pl-2 text-right tabular-nums font-medium">{formatAmount(item.profit)}</td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                </div>
            )}
        </div>
    );
}

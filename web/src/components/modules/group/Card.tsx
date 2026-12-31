import { lazy, memo, Suspense, useState, useMemo, useCallback, useEffect, useRef } from 'react';
import { ChevronDown, Trash2, X, Pencil, Filter, Loader2 } from 'lucide-react';
import { motion, AnimatePresence } from 'motion/react';
import { type Group, type GroupUpdateRequest, useDeleteGroup, useUpdateGroup } from '@/api/group';
import { useTranslations } from 'use-intl';
import { toast } from 'sonner';
import { cn } from '@/lib/utils';
import { CopyIconButton } from '@/components/common/CopyButton';
import { ModelRuleEditor } from '@/components/modules/model/RuleEditor';
import { ruleIsEmpty, type ModelAutoAddRule } from '@/api/model-rule';
import { IconButton } from '@/components/common/IconButton';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import type { SelectedMember } from './ItemList';
import { MemberList } from './ItemList';
import { memberKey } from './utils';
import type { GroupEditorValues } from './Editor';
import { canaryChanged } from './canary';
import { compareContextOverrides } from './autoRouting';
import {
    MorphingDialog,
    MorphingDialogContainer,
    MorphingDialogContent,
    MorphingDialogDescription,
    MorphingDialogTrigger,
    useMorphingDialog,
} from '@/components/ui/morphing-dialog';

const GroupEditor = lazy(() => import('./Editor').then((m) => ({ default: m.GroupEditor })));

interface EditDialogContentProps {
    group: Group;
    displayMembers: SelectedMember[];
    isSubmitting: boolean;
    onSubmit: (values: GroupEditorValues, onDone?: () => void) => void;
}

function EditDialogContent({ group, displayMembers, isSubmitting, onSubmit }: EditDialogContentProps) {
    const { setIsOpen } = useMorphingDialog();
    const t = useTranslations('group');
    return (
        <MorphingDialogDescription className="flex-1 min-h-0 overflow-hidden">
            <Suspense
                fallback={
                    <div className="flex h-full items-center justify-center text-muted-foreground">
                        <Loader2 className="size-5 animate-spin" />
                    </div>
                }
            >
                <GroupEditor
                    key={`edit-group-${group.id}`}
                    groupId={group.id}
                    initial={{
                        name: group.name,
                        mode: group.mode,
                        relay_config: group.relay_config,
                        members: displayMembers,
                    }}
                    submitText={t('detail.actions.save')}
                    submittingText={t('create.submitting')}
                    isSubmitting={isSubmitting}
                    onCancel={() => setIsOpen(false)}
                    onSubmit={(v) => onSubmit(v, () => setIsOpen(false))}
                />
            </Suspense>
        </MorphingDialogDescription>
    );
}

// rules 由分组页统一取一次下发, 不再每张卡各查一遍。
export const GroupCard = memo(function GroupCard({
    group,
    now,
    rules,
    expandSignal,
}: {
    group: Group;
    now: number;
    rules: Map<string, ModelAutoAddRule> | undefined;
    expandSignal?: { mode: 'expand' | 'collapse'; seq: number };
}) {
    const t = useTranslations('group');
    const updateGroup = useUpdateGroup();
    const activateItem = useUpdateGroup(); // 与配置提交分开持有: 共用一个实例会让点选成员点亮编辑弹窗的提交态。
    const deleteGroup = useDeleteGroup();

    const [expanded, setExpanded] = useState(false);
    const [confirmDelete, setConfirmDelete] = useState(false);
    const [members, setMembers] = useState<SelectedMember[]>([]);
    const isDragging = useRef(false);

    useEffect(() => {
        if (!expandSignal) return;
        setExpanded(expandSignal.mode === 'expand');
    }, [expandSignal]);

    // 成员的名称, 所属渠道与可用性由后端随分组给出, 此处只做展示形状的转换。
    // 不可用的成员同样列出: 否则用户看不到它的存在也就无法移除。
    const displayMembers = useMemo((): SelectedMember[] =>
        (group.items || []).map((item) => ({
            id: memberKey(item),
            channel_grant_id: item.channel_grant_id,
            channel_model_id: item.channel_model_id,
            name: item.model_name,
            enabled: item.available,
            channel_id: item.channel_id,
            channel_name: item.channel_name,
            key_name: item.key_name,
            key_count: item.key_count,
            available_key_count: item.available_key_count,
            protocols: item.protocols,
            context_length: item.context_length,
            max_output: item.max_output,
            item_id: item.id,
            user_price: item.user_price,
        })),
        [group.items]
    );

    useEffect(() => {
        if (!isDragging.current) setMembers([...displayMembers]);
    }, [displayMembers]);

    // 漏斗高亮表示这个分组里已经有模型被单独设过条件。不只看当前生效成员: 排查「这个模型为什么
    // 没被收进来」时, 被排除的往往正是没在用的那个, 只按当前成员高亮会把线索藏起来。
    const customized = useMemo(
        () => (group.items || []).some((item) => !ruleIsEmpty(rules?.get(item.model_name.toLowerCase()))),
        [group.items, rules]
    );

    const onSuccess = useCallback(() => toast.success(t('toast.updated')), [t]);
    const onError = useCallback((error: Error) => toast.error(t('toast.updateFailed'), { description: error.message }), [t]);

    const handleDragStart = useCallback(() => { isDragging.current = true; }, []);
    const handleDragFinish = useCallback(() => { isDragging.current = false; }, []);

    // 成员为整体替换, 拖拽与移除都直接提交当前排列, 优先级由提交顺序决定。
    const submitMembers = useCallback((next: SelectedMember[]) => {
        updateGroup.mutate(
            { id: group.id, items: next.map((m) => ({ channel_grant_id: m.channel_grant_id })) },
            { onSuccess, onError },
        );
    }, [group.id, updateGroup, onSuccess, onError]);

    const handleRemoveMember = useCallback((id: string) => {
        submitMembers(members.filter((m) => m.id !== id));
    }, [members, submitMembers]);

    // 点击当前成员即取消选择, 提交 0。
    const handleActivate = useCallback((itemId: number) => {
        if (group.mode !== 'manual' || activateItem.isPending) return;
        activateItem.mutate(
            { id: group.id, active_item_id: itemId === group.runtime.current_item_id ? 0 : itemId },
            { onSuccess, onError },
        );
    }, [activateItem, group.id, group.mode, group.runtime.current_item_id, onError, onSuccess]);

    const handleSubmitEdit = useCallback((values: GroupEditorValues, onDone?: () => void) => {
        const payload: GroupUpdateRequest & { id: number } = { id: group.id };

        if (values.name !== group.name) payload.name = values.name;
        if (values.mode !== group.mode) payload.mode = values.mode;
        if (
            (values.relay_config.auto_routing ?? '') !== (group.relay_config.auto_routing ?? '') ||
            (values.relay_config.auto_general ?? '') !== (group.relay_config.auto_general ?? '') ||
            (values.relay_config.auto_summary ?? '') !== (group.relay_config.auto_summary ?? '') ||
            (values.relay_config.auto_coding ?? '') !== (group.relay_config.auto_coding ?? '') ||
            (values.relay_config.auto_tool ?? '') !== (group.relay_config.auto_tool ?? '') ||
            (values.relay_config.auto_extract ?? '') !== (group.relay_config.auto_extract ?? '') ||
            (values.relay_config.auto_tool_verified ?? '') !== (group.relay_config.auto_tool_verified ?? '') ||
            compareContextOverrides(values.relay_config.auto_context_overrides, group.relay_config.auto_context_overrides) ||
            (values.relay_config.auto_ramp_percent ?? 0) !== (group.relay_config.auto_ramp_percent ?? 0) ||
            compareContextOverrides(values.relay_config.auto_task_ramp_percent, group.relay_config.auto_task_ramp_percent) ||
            (values.relay_config.auto_responses_tool_verified ?? '') !== (group.relay_config.auto_responses_tool_verified ?? '') ||
            (values.relay_config.auto_anthropic_tool_verified ?? '') !== (group.relay_config.auto_anthropic_tool_verified ?? '') ||
            !!values.relay_config.auto_require_anthropic_stream_probe !== !!group.relay_config.auto_require_anthropic_stream_probe ||
            (values.relay_config.auto_anthropic_stream_verified ?? '') !== (group.relay_config.auto_anthropic_stream_verified ?? '') ||
            (values.relay_config.auto_fallback_failures ?? 0) !== (group.relay_config.auto_fallback_failures ?? 0) ||
            (values.relay_config.auto_fallback_seconds ?? 0) !== (group.relay_config.auto_fallback_seconds ?? 0) ||
            (values.relay_config.auto_sticky_seconds ?? 0) !== (group.relay_config.auto_sticky_seconds ?? 0) ||
            (values.relay_config.auto_fallback_no_candidate ?? false) !== (group.relay_config.auto_fallback_no_candidate ?? false) ||
            (values.relay_config.auto_explore_percent ?? 0) !== (group.relay_config.auto_explore_percent ?? 0) ||
            (values.relay_config.auto_min_task_score ?? 0) !== (group.relay_config.auto_min_task_score ?? 0) ||
            (values.relay_config.auto_min_quality_score ?? 0) !== (group.relay_config.auto_min_quality_score ?? 0) ||
            (values.relay_config.auto_min_success_rate ?? 0) !== (group.relay_config.auto_min_success_rate ?? 0) ||
            !!values.relay_config.auto_pareto_enabled !== !!group.relay_config.auto_pareto_enabled ||
            (values.relay_config.auto_quality_weight ?? 0) !== (group.relay_config.auto_quality_weight ?? 0) ||
            (values.relay_config.auto_price_weight ?? 0) !== (group.relay_config.auto_price_weight ?? 0) ||
            (values.relay_config.auto_latency_weight ?? 0) !== (group.relay_config.auto_latency_weight ?? 0) ||
            (values.relay_config.auto_success_weight ?? 0) !== (group.relay_config.auto_success_weight ?? 0) ||
            values.relay_config.member_max_attempts !== group.relay_config.member_max_attempts ||
            values.relay_config.member_retry_interval_seconds !== group.relay_config.member_retry_interval_seconds ||
            values.relay_config.member_non_stream_response_timeout_seconds !== group.relay_config.member_non_stream_response_timeout_seconds ||
            values.relay_config.member_stream_first_event_timeout_seconds !== group.relay_config.member_stream_first_event_timeout_seconds ||
            values.relay_config.member_cooldown_seconds !== group.relay_config.member_cooldown_seconds ||
            values.relay_config.member_affinity_seconds !== group.relay_config.member_affinity_seconds ||
            values.relay_config.price_metric !== group.relay_config.price_metric ||
            values.relay_config.metric_window_size !== group.relay_config.metric_window_size ||
            values.relay_config.score_price_weight !== group.relay_config.score_price_weight ||
            values.relay_config.score_latency_weight !== group.relay_config.score_latency_weight ||
            values.relay_config.score_success_weight !== group.relay_config.score_success_weight ||
            values.relay_config.reliability_floor !== group.relay_config.reliability_floor ||
            (values.relay_config.standby_grant_id ?? 0) !== (group.relay_config.standby_grant_id ?? 0) ||
            (values.relay_config.standby_after_failures ?? 0) !== (group.relay_config.standby_after_failures ?? 0) ||
            // 灰度四项单独比: 用户 ID 是集合语义, 顺序不同不算改动, 交给 canaryChanged 统一判定。
            canaryChanged(values.relay_config, group.relay_config)
        ) payload.relay_config = values.relay_config;
        // 成员集合与顺序有任一处不同就整体提交; 后端按授权主键匹配, 已有成员保留其主键与统计。
        const nextGrantIDs = values.members.map((m) => m.channel_grant_id);
        const currentGrantIDs = (group.items || []).map((item) => item.channel_grant_id);
        if (nextGrantIDs.length !== currentGrantIDs.length || nextGrantIDs.some((id, i) => id !== currentGrantIDs[i])) {
            payload.items = nextGrantIDs.map((channel_grant_id) => ({ channel_grant_id }));
        }

        if (Object.keys(payload).length === 1) {
            onDone?.();
            return;
        }

        updateGroup.mutate(payload, {
            onSuccess: () => {
                onSuccess();
                onDone?.();
            },
            onError,
        });
    }, [group.id, group.items, group.mode, group.name, group.relay_config, onSuccess, onError, updateGroup]);

    const availableCount = useMemo(
        () => displayMembers.filter((m) => m.enabled).length,
        [displayMembers]
    );

    const modeLabels: Record<Group['mode'], string> = {
        manual: t('form.manual'),
        failover: t('form.failover'),
        price: t('form.price'),
        latency: t('form.latency'),
        success: t('form.success'),
        score: t('form.score'),
        random: t('form.random'),
    };
    const modeLabel = modeLabels[group.mode] ?? group.mode;

    return (
        <article className="workspace-card flex flex-col rounded-3xl border border-border bg-card text-card-foreground p-4">
            <header
                role="button"
                tabIndex={0}
                aria-expanded={expanded}
                title={expanded ? t('card.collapseHint') : t('card.expandHint')}
                onClick={() => setExpanded((v) => !v)}
                onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault();
                        setExpanded((v) => !v);
                    }
                }}
                className="flex cursor-pointer select-none items-start justify-between relative overflow-visible rounded-xl -mx-1 px-1 -my-1 py-1 transition-colors hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
                <div className="relative flex-1 mr-2 min-w-0 group/title">
                    <div className="flex items-center gap-1.5 min-w-0">
                        <ChevronDown
                            className={cn(
                                'size-4 shrink-0 text-muted-foreground transition-transform duration-200',
                                expanded && 'rotate-180'
                            )}
                            aria-hidden="true"
                        />
                        <Tooltip>
                            <TooltipTrigger asChild>
                                <h3 className="text-lg font-bold truncate">{group.name}</h3>
                            </TooltipTrigger>
                            <TooltipContent key={group.name} side="top" sideOffset={10} align="center">
                                {group.name}
                            </TooltipContent>
                        </Tooltip>
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-1.5 pl-5.5 text-xs text-muted-foreground">
                        <span className="inline-flex items-center rounded-md border border-border/70 bg-muted/50 px-1.5 py-0.5 text-[11px] font-medium text-foreground/80">
                            {modeLabel}
                        </span>
                        {displayMembers.length === 0 ? (
                            <span className="inline-flex items-center rounded-md border border-border/60 bg-background/60 px-1.5 py-0.5 text-[11px]">
                                {t('card.empty')}
                            </span>
                        ) : (
                            <span
                                className={cn(
                                    'inline-flex items-center rounded-md border px-1.5 py-0.5 text-[11px] font-medium',
                                    availableCount > 0
                                        ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                                        : 'border-destructive/30 bg-destructive/10 text-destructive'
                                )}
                            >
                                {t('card.memberSummary', { available: availableCount, total: displayMembers.length })}
                            </span>
                        )}
                    </div>
                </div>

                {/* 自动添加条件的入口放在分组卡片上, 是因为用户从上游拿到的新模型名往往还没有渠道供货,
                    在价格页里根本不存在, 只能从「这个分组在用的模型」这里点进去设。
                    按钮常驻不藏进悬浮态: 藏起来等于又把它变得难找, 而难找正是这次要修的问题。 */}
                <div
                    className="flex items-center gap-1 shrink-0"
                    onClick={(e) => e.stopPropagation()}
                    onKeyDown={(e) => e.stopPropagation()}
                >
                    <ModelRuleEditor
                        nameEntry
                        rule={undefined}
                        trigger={
                            <button
                                type="button"
                                title={customized ? t('rule.customized') : t('rule.open')}
                                className={cn(
                                    'h-7 w-7 flex items-center justify-center rounded-lg transition-colors',
                                    customized
                                        ? 'bg-primary/15 text-primary hover:bg-primary/25'
                                        : 'text-muted-foreground hover:bg-muted hover:text-foreground'
                                )}
                            >
                                <Filter className="size-4" />
                            </button>
                        }
                    />

                    <MorphingDialog>
                        {/* trigger 自身渲染 motion.div 承担弹窗形变, 故由它出元素, IconButton 只补样式。 */}
                        <IconButton asChild className="size-7">
                            <MorphingDialogTrigger>
                                <Pencil className="size-4" />
                            </MorphingDialogTrigger>
                        </IconButton>

                        <MorphingDialogContainer>
                            <MorphingDialogContent
                                dismissOnClickOutside={false}
                                className="relative w-full max-w-5xl bg-card text-card-foreground px-3 py-3 sm:px-5 rounded-2xl sm:rounded-3xl h-[calc(100dvh-2rem)] flex flex-col overflow-hidden"
                            >
                                <EditDialogContent
                                    group={group}
                                    displayMembers={displayMembers}
                                    isSubmitting={updateGroup.isPending}
                                    onSubmit={handleSubmitEdit}
                                />
                            </MorphingDialogContent>
                        </MorphingDialogContainer>
                    </MorphingDialog>

                    {/* CopyIconButton 自带按钮元素与复制成功的图标切换, 故以 asChild 交给它渲染。 */}
                    <IconButton asChild className="size-7">
                        <CopyIconButton
                            text={group.name}
                            copyIconClassName="size-4"
                            checkIconClassName="size-4 text-primary"
                        />
                    </IconButton>
                    {/* asChild 保留 motion.button: 它与确认态共享 layoutId, 换成普通按钮会丢掉形变动画。 */}
                    {!confirmDelete && (
                        <IconButton asChild className="size-7 hover:text-destructive">
                            <motion.button layoutId={`delete-btn-group-${group.id}`} type="button" onClick={() => setConfirmDelete(true)}>
                                <Trash2 className="size-4" />
                            </motion.button>
                        </IconButton>
                    )}
                </div>

                <AnimatePresence>
                    {confirmDelete && (
                        <motion.div
                            layoutId={`delete-btn-group-${group.id}`}
                            onClick={(e) => e.stopPropagation()}
                            onKeyDown={(e) => e.stopPropagation()}
                            className="absolute inset-0 flex items-center justify-center gap-2 bg-destructive p-2 rounded-xl"
                            transition={{ type: 'spring', stiffness: 400, damping: 30 }}
                        >
                            <button type="button" onClick={() => setConfirmDelete(false)} className="flex h-7 w-7 items-center justify-center rounded-lg bg-destructive-foreground/20 text-destructive-foreground transition-all hover:bg-destructive-foreground/30 active:scale-95">
                                <X className="size-4" />
                            </button>
                            <button type="button" onClick={() => deleteGroup.mutate(group.id, {
                                onSuccess: () => toast.success(t('toast.deleted')),
                                onError: (error) => toast.error(t('toast.deleteFailed'), { description: error.message }),
                            })} disabled={deleteGroup.isPending} className="flex-1 h-7 flex items-center justify-center gap-2 rounded-lg bg-destructive-foreground text-destructive text-sm font-semibold transition-all hover:bg-destructive-foreground/90 active:scale-[0.98] disabled:opacity-50 disabled:cursor-not-allowed">
                                <Trash2 className="size-3.5" />
                                {t('detail.actions.confirmDelete')}
                            </button>
                        </motion.div>
                    )}
                </AnimatePresence>
            </header>

            {expanded && (
                <section className="mt-3 rounded-xl border border-border/50 bg-muted/30 overflow-hidden relative h-101">
                    <MemberList
                        members={members}
                        onReorder={setMembers}
                        onRemove={handleRemoveMember}
                        onActivate={group.mode === 'manual' ? handleActivate : undefined}
                        activeItemId={group.runtime.current_item_id}
                        group={group}
                        now={now}
                        onDragStart={handleDragStart}
                        onDrop={submitMembers}
                        onDragFinish={handleDragFinish}
                        autoScrollOnAdd={false}
                        layoutScope={`card-${group.id}`}
                    />
                </section>
            )}
        </article >
    );
});

import { useMemo, useState } from 'react';
import { useTranslations } from 'use-intl';
import { FlaskConical, Loader2, Minimize2, Pencil, Play, Plus, Trash2, X } from 'lucide-react';
import { toast } from 'sonner';
import {
    useContextCompactRules,
    useCreateContextCompactRule,
    useDeleteContextCompactRule,
    usePreviewContextCompact,
    useUpdateContextCompactRule,
    type CompactPreviewProtocol,
    type CompactStrategy,
    type ContextCompactPreviewResponse,
    type ContextCompactRule,
} from '@/api/context-compact';
import { useGroupList } from '@/api/group';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { cn } from '@/lib/utils';

const STRATEGIES: CompactStrategy[] = ['hybrid', 'prune', 'summarize'];

function formatTokens(n: number) {
    if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
    if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
    return String(n);
}

export function SettingContextCompact() {
    const t = useTranslations('setting');
    const rulesQuery = useContextCompactRules();
    const { data: groups = [] } = useGroupList();
    const createMut = useCreateContextCompactRule();
    const updateMut = useUpdateContextCompactRule();
    const deleteMut = useDeleteContextCompactRule();
    const previewMut = usePreviewContextCompact();

    const modelOptions = useMemo(() => {
        const set = new Set<string>();
        for (const g of groups) {
            if (g.name?.trim()) set.add(g.name.trim());
        }
        return Array.from(set).sort();
    }, [groups]);

    const [editingId, setEditingId] = useState<number | null>(null);
    const [showForm, setShowForm] = useState(false);
    const [testingRule, setTestingRule] = useState<ContextCompactRule | null>(null);
    const [previewProtocol, setPreviewProtocol] = useState<CompactPreviewProtocol>('responses');
    const [sampleSize, setSampleSize] = useState<'standard' | 'large'>('large');
    const [previewResult, setPreviewResult] = useState<ContextCompactPreviewResponse | null>(null);

    const openTest = (rule: ContextCompactRule) => {
        setTestingRule(rule);
        setPreviewResult(null);
        setSampleSize(rule.trigger_tokens >= 100000 ? 'large' : 'standard');
    };

    const runPreview = async () => {
        if (!testingRule) return;
        const turns = sampleSize === 'large' ? 36 : 18;
        const toolLen = sampleSize === 'large' ? 32000 : 10000;
        try {
            const res = await previewMut.mutateAsync({
                rule_id: testingRule.id,
                protocol: previewProtocol,
                sample_turns: turns,
                sample_tool_len: toolLen,
            });
            setPreviewResult(res);
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('contextCompact.saveFailed'));
        }
    };
    const [modelPattern, setModelPattern] = useState('*');
    const [strategy, setStrategy] = useState<CompactStrategy>('hybrid');
    const [triggerTokens, setTriggerTokens] = useState('32000');
    const [keepRecentTurns, setKeepRecentTurns] = useState('6');
    const [maxToolChars, setMaxToolChars] = useState('1200');
    const [summaryModel, setSummaryModel] = useState('');
    const [summaryMaxTokens, setSummaryMaxTokens] = useState('1024');
    const [summaryPrompt, setSummaryPrompt] = useState('');

    const resetForm = () => {
        setEditingId(null);
        setModelPattern('*');
        setStrategy('hybrid');
        setTriggerTokens('32000');
        setKeepRecentTurns('6');
        setMaxToolChars('1200');
        setSummaryModel('');
        setSummaryMaxTokens('1024');
        setSummaryPrompt('');
    };

    const openCreate = () => {
        resetForm();
        setShowForm(true);
    };

    const openEdit = (rule: ContextCompactRule) => {
        setEditingId(rule.id);
        setModelPattern(rule.model_pattern);
        setStrategy(rule.strategy);
        setTriggerTokens(String(rule.trigger_tokens));
        setKeepRecentTurns(String(rule.keep_recent_turns));
        setMaxToolChars(String(rule.max_tool_result_chars));
        setSummaryModel(rule.summary_model || '');
        setSummaryMaxTokens(String(rule.summary_max_tokens || 1024));
        setSummaryPrompt(rule.summary_prompt || '');
        setShowForm(true);
    };

    const handleSave = async () => {
        if (!modelPattern.trim()) {
            toast.error(t('contextCompact.modelRequired'));
            return;
        }
        const payload = {
            model_pattern: modelPattern.trim(),
            strategy,
            trigger_tokens: parseInt(triggerTokens, 10) || 32000,
            keep_recent_turns: parseInt(keepRecentTurns, 10) || 6,
            max_tool_result_chars: parseInt(maxToolChars, 10) || 1200,
            summary_model: summaryModel.trim(),
            summary_max_tokens: parseInt(summaryMaxTokens, 10) || 1024,
            summary_prompt: summaryPrompt.trim(),
        };
        try {
            if (editingId) {
                await updateMut.mutateAsync({ id: editingId, input: payload });
            } else {
                await createMut.mutateAsync({ ...payload, enabled: true });
            }
            toast.success(t('contextCompact.saved'));
            setShowForm(false);
            resetForm();
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('contextCompact.saveFailed'));
        }
    };

    const handleToggle = async (rule: ContextCompactRule, enabled: boolean) => {
        try {
            await updateMut.mutateAsync({
                id: rule.id,
                input: {
                    model_pattern: rule.model_pattern,
                    enabled,
                    strategy: rule.strategy,
                    trigger_tokens: rule.trigger_tokens,
                    keep_recent_turns: rule.keep_recent_turns,
                    max_tool_result_chars: rule.max_tool_result_chars,
                    summary_model: rule.summary_model,
                    summary_max_tokens: rule.summary_max_tokens,
                    summary_prompt: rule.summary_prompt,
                },
            });
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('contextCompact.saveFailed'));
        }
    };

    const rules = rulesQuery.data?.items ?? [];
    const totalTriggers = rulesQuery.data?.total_triggers ?? 0;
    const totalSaved = rulesQuery.data?.total_tokens_saved ?? 0;
    const saving = createMut.isPending || updateMut.isPending;

    return (
        <div className="space-y-4 rounded-3xl border border-border bg-card p-5">
            <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="space-y-1">
                    <div className="flex items-center gap-2">
                        <Minimize2 className="size-4 text-primary" />
                        <h3 className="text-sm font-semibold text-card-foreground">{t('contextCompact.title')}</h3>
                    </div>
                    <p className="text-xs text-muted-foreground">{t('contextCompact.desc')}</p>
                </div>
                <Button type="button" size="sm" className="h-8 rounded-xl text-xs" onClick={openCreate}>
                    <Plus className="size-3.5" />
                    {t('contextCompact.addRule')}
                </Button>
            </div>

            <div className="grid grid-cols-2 gap-2">
                <div className="rounded-2xl border border-border/60 bg-muted/30 px-3 py-2">
                    <div className="text-[11px] text-muted-foreground">{t('contextCompact.totalTriggers')}</div>
                    <div className="text-base font-semibold tabular-nums text-foreground">{totalTriggers}</div>
                </div>
                <div className="rounded-2xl border border-border/60 bg-muted/30 px-3 py-2">
                    <div className="text-[11px] text-muted-foreground">{t('contextCompact.totalSaved')}</div>
                    <div className="text-base font-semibold tabular-nums text-emerald-600 dark:text-emerald-400">
                        {formatTokens(totalSaved)}
                    </div>
                </div>
            </div>

            {showForm && (
                <div className="space-y-3 rounded-2xl border border-primary/25 bg-muted/20 p-3.5">
                    <div className="space-y-1">
                        <Label className="text-xs">{t('contextCompact.modelPattern')}</Label>
                        <Input
                            list="compact-model-options"
                            value={modelPattern}
                            onChange={(e) => setModelPattern(e.target.value)}
                            placeholder="*, claude-*, gpt-5"
                            className="h-8 rounded-xl font-mono text-xs"
                        />
                        <datalist id="compact-model-options">
                            <option value="*" />
                            {modelOptions.map((m) => (
                                <option key={m} value={m} />
                            ))}
                        </datalist>
                        <p className="text-[11px] text-muted-foreground">{t('contextCompact.modelHint')}</p>
                    </div>

                    <div className="space-y-1">
                        <Label className="text-xs">{t('contextCompact.strategyLabel')}</Label>
                        <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-3">
                            {STRATEGIES.map((s) => (
                                <button
                                    key={s}
                                    type="button"
                                    onClick={() => setStrategy(s)}
                                    className={cn(
                                        'rounded-xl border px-2.5 py-2 text-left text-xs transition-colors',
                                        strategy === s
                                            ? 'border-primary bg-primary/10 font-medium text-primary'
                                            : 'border-border bg-background text-muted-foreground hover:text-foreground',
                                    )}
                                >
                                    <div>{t(`contextCompact.strategy.${s}.title`)}</div>
                                    <div className="mt-0.5 text-[10px] opacity-80">{t(`contextCompact.strategy.${s}.desc`)}</div>
                                </button>
                            ))}
                        </div>
                    </div>

                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                        <div className="space-y-1">
                            <Label className="text-xs">{t('contextCompact.triggerTokens')}</Label>
                            <Input type="number" min={1000} step={1000} value={triggerTokens} onChange={(e) => setTriggerTokens(e.target.value)} className="h-8 rounded-xl text-xs" />
                        </div>
                        <div className="space-y-1">
                            <Label className="text-xs">{t('contextCompact.keepRecentTurns')}</Label>
                            <Input type="number" min={1} max={100} value={keepRecentTurns} onChange={(e) => setKeepRecentTurns(e.target.value)} className="h-8 rounded-xl text-xs" />
                        </div>
                        <div className="space-y-1">
                            <Label className="text-xs">{t('contextCompact.maxToolChars')}</Label>
                            <Input type="number" min={200} step={200} value={maxToolChars} onChange={(e) => setMaxToolChars(e.target.value)} className="h-8 rounded-xl text-xs" />
                        </div>
                    </div>

                    {strategy !== 'prune' && (
                        <div className="space-y-2 border-t border-border/60 pt-2.5">
                            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                                <div className="space-y-1">
                                    <Label className="text-xs">{t('contextCompact.summaryModel')}</Label>
                                    <Input
                                        list="compact-model-options"
                                        value={summaryModel}
                                        onChange={(e) => setSummaryModel(e.target.value)}
                                        placeholder={t('contextCompact.summaryModelPlaceholder')}
                                        className="h-8 rounded-xl text-xs"
                                    />
                                </div>
                                <div className="space-y-1">
                                    <Label className="text-xs">{t('contextCompact.summaryMaxTokens')}</Label>
                                    <Input type="number" min={128} max={8192} step={128} value={summaryMaxTokens} onChange={(e) => setSummaryMaxTokens(e.target.value)} className="h-8 rounded-xl text-xs" />
                                </div>
                            </div>
                            <div className="space-y-1">
                                <Label className="text-xs">{t('contextCompact.summaryPrompt')}</Label>
                                <textarea
                                    rows={2}
                                    value={summaryPrompt}
                                    onChange={(e) => setSummaryPrompt(e.target.value)}
                                    placeholder={t('contextCompact.summaryPromptPlaceholder')}
                                    className="w-full rounded-xl border border-input bg-background px-2.5 py-1.5 text-xs outline-hidden focus:ring-2 focus:ring-ring"
                                />
                            </div>
                            <p className="text-[11px] text-amber-700 dark:text-amber-300">{t('contextCompact.billingNote')}</p>
                        </div>
                    )}

                    <div className="flex justify-end gap-2">
                        <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            className="h-8 rounded-xl text-xs"
                            onClick={() => {
                                setShowForm(false);
                                resetForm();
                            }}
                        >
                            {t('contextCompact.cancel')}
                        </Button>
                        <Button type="button" size="sm" className="h-8 rounded-xl text-xs" onClick={() => void handleSave()} disabled={saving}>
                            {saving && <Loader2 className="size-3.5 animate-spin" />}
                            {t('contextCompact.save')}
                        </Button>
                    </div>
                </div>
            )}

            {rulesQuery.isLoading ? (
                <div className="flex justify-center py-6 text-muted-foreground">
                    <Loader2 className="size-4 animate-spin" />
                </div>
            ) : rules.length === 0 ? (
                <div className="rounded-2xl border border-dashed border-border p-5 text-center text-xs text-muted-foreground">
                    {t('contextCompact.empty')}
                </div>
            ) : (
                <div className="space-y-2">
                    {rules.map((rule) => (
                        <div key={rule.id} className="flex flex-wrap items-center justify-between gap-2 rounded-2xl border border-border/70 bg-muted/20 px-3 py-2.5">
                            <div className="min-w-0 space-y-1">
                                <div className="flex flex-wrap items-center gap-1.5">
                                    <span className="font-mono text-xs font-semibold text-foreground">{rule.model_pattern}</span>
                                    <Badge variant="secondary" className="text-[10px]">
                                        {t(`contextCompact.strategy.${rule.strategy}.title`)}
                                    </Badge>
                                    <span className="text-[11px] text-muted-foreground tabular-nums">
                                        {t('contextCompact.ruleMeta', {
                                            tokens: formatTokens(rule.trigger_tokens),
                                            turns: rule.keep_recent_turns,
                                        })}
                                    </span>
                                </div>
                                <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground tabular-nums">
                                    <span>{t('contextCompact.ruleHits', { count: rule.trigger_count })}</span>
                                    <span className="text-emerald-600 dark:text-emerald-400">
                                        {t('contextCompact.ruleSaved', { tokens: formatTokens(rule.tokens_saved) })}
                                    </span>
                                    {rule.summary_model && <span className="font-mono">{rule.summary_model}</span>}
                                </div>
                            </div>
                            <div className="flex items-center gap-1.5">
                                <Switch checked={rule.enabled} onCheckedChange={(v) => void handleToggle(rule, v)} />
                                <Button
                                    type="button"
                                    variant="ghost"
                                    size="sm"
                                    className="h-7 px-2"
                                    title={t('contextCompact.testRule')}
                                    aria-label={t('contextCompact.testRule')}
                                    onClick={() => openTest(rule)}
                                >
                                    <FlaskConical className="size-3.5" />
                                </Button>
                                <Button type="button" variant="ghost" size="sm" className="h-7 px-2" onClick={() => openEdit(rule)}>
                                    <Pencil className="size-3.5" />
                                </Button>
                                <Button
                                    type="button"
                                    variant="ghost"
                                    size="sm"
                                    className="h-7 px-2 text-destructive"
                                    onClick={() => void deleteMut.mutateAsync(rule.id)}
                                >
                                    <Trash2 className="size-3.5" />
                                </Button>
                            </div>
                        </div>
                    ))}
                </div>
            )}

            {testingRule && (
                <div className="space-y-3 rounded-2xl border border-primary/25 bg-muted/20 p-3.5">
                    <div className="flex items-start justify-between gap-2">
                        <div className="space-y-0.5">
                            <div className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                                <FlaskConical className="size-3.5 text-primary" />
                                <span>{t('contextCompact.preview.title', { pattern: testingRule.model_pattern })}</span>
                            </div>
                            <p className="text-[11px] text-muted-foreground">{t('contextCompact.preview.desc')}</p>
                        </div>
                        <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            className="h-6 w-6 p-0"
                            onClick={() => {
                                setTestingRule(null);
                                setPreviewResult(null);
                            }}
                        >
                            <X className="size-3.5" />
                        </Button>
                    </div>

                    <div className="flex flex-wrap items-end gap-3">
                        <div className="space-y-1">
                            <div className="text-[11px] text-muted-foreground">{t('contextCompact.preview.protocolLabel')}</div>
                            <div className="flex flex-wrap gap-1">
                                {(['responses', 'openai', 'anthropic'] as const).map((p) => (
                                    <button
                                        key={p}
                                        type="button"
                                        onClick={() => setPreviewProtocol(p)}
                                        className={cn(
                                            'rounded-lg border px-2.5 py-1 text-[11px] transition-colors',
                                            previewProtocol === p
                                                ? 'border-primary bg-primary/10 font-medium text-primary'
                                                : 'border-border bg-background text-muted-foreground hover:text-foreground',
                                        )}
                                    >
                                        {t(`contextCompact.preview.protocol.${p}`)}
                                    </button>
                                ))}
                            </div>
                        </div>

                        <div className="space-y-1">
                            <div className="text-[11px] text-muted-foreground">{t('contextCompact.preview.sampleLabel')}</div>
                            <div className="flex flex-wrap gap-1">
                                {(['standard', 'large'] as const).map((s) => (
                                    <button
                                        key={s}
                                        type="button"
                                        onClick={() => setSampleSize(s)}
                                        className={cn(
                                            'rounded-lg border px-2.5 py-1 text-[11px] transition-colors',
                                            sampleSize === s
                                                ? 'border-primary bg-primary/10 font-medium text-primary'
                                                : 'border-border bg-background text-muted-foreground hover:text-foreground',
                                        )}
                                    >
                                        {t(`contextCompact.preview.sample.${s}`)}
                                    </button>
                                ))}
                            </div>
                        </div>

                        <Button
                            type="button"
                            size="sm"
                            className="ml-auto h-7 rounded-xl text-xs"
                            disabled={previewMut.isPending}
                            onClick={() => void runPreview()}
                        >
                            {previewMut.isPending ? <Loader2 className="size-3 animate-spin" /> : <Play className="size-3" />}
                            {t('contextCompact.preview.run')}
                        </Button>
                    </div>

                    {previewResult && (
                        <div className="space-y-2 rounded-xl border border-border/70 bg-background/80 p-3">
                            <div className="flex flex-wrap items-center gap-2">
                                <Badge variant={previewResult.compacted ? 'default' : 'secondary'} className="text-[10px]">
                                    {previewResult.compacted
                                        ? t('contextCompact.preview.compacted')
                                        : t('contextCompact.preview.notCompacted')}
                                </Badge>
                                {previewResult.would_summarize && (
                                    <Badge variant="outline" className="border-amber-500/40 text-[10px] text-amber-700 dark:text-amber-300">
                                        {t('contextCompact.preview.wouldSummarize')}
                                    </Badge>
                                )}
                                <span className="text-[11px] text-muted-foreground">
                                    {t(`contextCompact.preview.reason.${previewResult.reason}`, {
                                        before: formatTokens(previewResult.tokens_before),
                                        threshold: formatTokens(previewResult.trigger_tokens),
                                        turns: previewResult.keep_recent_turns,
                                    })}
                                </span>
                            </div>

                            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                                <div className="rounded-lg bg-muted/40 px-2.5 py-1.5">
                                    <div className="text-[10px] text-muted-foreground">{t('contextCompact.preview.before')}</div>
                                    <div className="text-xs font-semibold tabular-nums">{formatTokens(previewResult.tokens_before)}</div>
                                </div>
                                <div className="rounded-lg bg-muted/40 px-2.5 py-1.5">
                                    <div className="text-[10px] text-muted-foreground">{t('contextCompact.preview.after')}</div>
                                    <div className="text-xs font-semibold tabular-nums">{formatTokens(previewResult.tokens_after)}</div>
                                </div>
                                <div className="rounded-lg bg-muted/40 px-2.5 py-1.5">
                                    <div className="text-[10px] text-muted-foreground">{t('contextCompact.preview.saved')}</div>
                                    <div className="text-xs font-semibold tabular-nums text-emerald-600 dark:text-emerald-400">
                                        {formatTokens(previewResult.tokens_saved)} ({previewResult.saved_percent}%)
                                    </div>
                                </div>
                                <div className="rounded-lg bg-muted/40 px-2.5 py-1.5">
                                    <div className="text-[10px] text-muted-foreground">{t('contextCompact.preview.strategy')}</div>
                                    <div className="text-xs font-semibold font-mono">{previewResult.strategy_used || '—'}</div>
                                </div>
                            </div>

                            {previewResult.would_summarize && (
                                <p className="text-[11px] text-amber-700 dark:text-amber-300">{t('contextCompact.preview.wouldSummarizeHint')}</p>
                            )}
                        </div>
                    )}
                </div>
            )}

            <p className="text-[11px] text-muted-foreground">{t('contextCompact.optOutHint')}</p>
        </div>
    );
}

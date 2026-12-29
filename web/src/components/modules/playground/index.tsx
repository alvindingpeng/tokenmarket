import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import {
    ArrowUp,
    BookText,
    Eye,
    EyeOff,
    FlaskConical,
    KeyRound,
    Loader2,
    Plug,
    Plus,
    SlidersHorizontal,
    Sparkles,
    Square,
    Trash2,
    X,
} from 'lucide-react';
import { toast } from 'sonner';
import { useAPIKeyList } from '@/api/apikey';
import { useGroupList } from '@/api/group';
import { usePublicMCPServers } from '@/api/platform-p3';
import {
    callPlaygroundMCPTool,
    streamPlaygroundChat,
    type PlaygroundMessage,
    type PlaygroundStreamMetrics,
    type PlaygroundToolSchema,
} from '@/api/playground';
import type { PromptTemplate } from '@/api/prompts';
import { useAppStore } from '@/stores/app';
import { usePlaygroundStore } from '@/stores/playground';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { cn } from '@/lib/utils';
import { PromptStudioDialog } from './PromptStudioDialog';

type MCPExecutionLog = {
    server: string;
    toolName: string;
    arguments: string;
    output: string;
    durationMs: number;
    cost?: string;
    isError?: boolean;
};

type ChatTurn = {
    id: string;
    role: 'user' | 'assistant';
    content: string;
    reasoning?: string;
    error?: string;
    streaming?: boolean;
    metrics?: PlaygroundStreamMetrics;
    toolLogs?: MCPExecutionLog[];
};

type CompareCardState = {
    model: string;
    content: string;
    reasoning: string;
    error?: string;
    streaming: boolean;
    metrics?: PlaygroundStreamMetrics;
};

const SLOT_LABELS = ['A', 'B', 'C', 'D'];
const MAX_COMPARE_MODELS = 4;
const MIN_COMPARE_MODELS = 2;

function MetricsRow({
    metrics,
    bestTTFT,
    bestTPS,
    bestCost,
}: {
    metrics?: PlaygroundStreamMetrics;
    bestTTFT?: boolean;
    bestTPS?: boolean;
    bestCost?: boolean;
}) {
    const t = useTranslations('playground');
    if (!metrics) return null;
    return (
        <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground tabular-nums">
            {metrics.firstTokenMs !== undefined && (
                <span
                    className={cn(
                        'rounded-md px-1.5 py-0.5',
                        bestTTFT ? 'bg-sky-500/15 font-medium text-sky-700 dark:text-sky-300' : 'bg-muted/70',
                    )}
                >
                    {t('metrics.ttft')}: {metrics.firstTokenMs}ms
                </span>
            )}
            <span className="rounded-md bg-muted/70 px-1.5 py-0.5">
                {t('metrics.duration')}: {(metrics.durationMs / 1000).toFixed(2)}s
            </span>
            {metrics.tokensPerSec !== undefined && (
                <span
                    className={cn(
                        'rounded-md px-1.5 py-0.5',
                        bestTPS
                            ? 'bg-emerald-500/20 font-medium text-emerald-700 dark:text-emerald-300'
                            : 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
                    )}
                >
                    {metrics.tokensPerSec} tok/s
                </span>
            )}
            {(metrics.promptTokens !== undefined || metrics.completionTokens !== undefined) && (
                <span className="rounded-md bg-muted/70 px-1.5 py-0.5">
                    {t('metrics.tokens', {
                        in: metrics.promptTokens ?? 0,
                        out: metrics.completionTokens ?? 0,
                    })}
                </span>
            )}
            {metrics.estimatedCost !== undefined && (
                <span
                    className={cn(
                        'rounded-md px-1.5 py-0.5',
                        bestCost ? 'bg-amber-500/20 font-medium text-amber-700 dark:text-amber-300' : 'bg-muted/70',
                    )}
                >
                    ${metrics.estimatedCost.toFixed(metrics.estimatedCost < 0.01 ? 6 : 4)}
                </span>
            )}
            {metrics.promptTag && (
                <span className="rounded-md bg-primary/10 px-1.5 py-0.5 font-mono text-primary">
                    {metrics.promptTag}
                </span>
            )}
        </div>
    );
}

export function Playground() {
    const t = useTranslations('playground');
    const setCurrentPage = useAppStore((state) => state.setCurrentPage);
    const preselectedModel = usePlaygroundStore((state) => state.preselectedModel);
    const setPreselectedModel = usePlaygroundStore((state) => state.setPreselectedModel);

    const { data: apiKeys = [] } = useAPIKeyList();
    const { data: groups = [] } = useGroupList();
    const { data: mcpServers = [] } = usePublicMCPServers();

    const enabledKeys = useMemo(() => apiKeys.filter((k) => k.enabled), [apiKeys]);
    const modelNames = useMemo(() => {
        const set = new Set<string>();
        if (preselectedModel.trim()) set.add(preselectedModel.trim());
        for (const group of groups) {
            if (group.name?.trim()) set.add(group.name.trim());
        }
        return Array.from(set);
    }, [groups, preselectedModel]);

    const [mode, setMode] = useState<'single' | 'compare'>('single');
    const [selectedKeyId, setSelectedKeyId] = useState<string>('');
    const [modelA, setModelA] = useState<string>('');
    const [compareModels, setCompareModels] = useState<string[]>(['', '']);
    const [blindMode, setBlindMode] = useState(false);
    const [revealed, setRevealed] = useState(false);
    const [winnerSlot, setWinnerSlot] = useState<number | null>(null);

    const [showParams, setShowParams] = useState(false);
    const [promptStudioOpen, setPromptStudioOpen] = useState(false);
    const [activePromptRef, setActivePromptRef] = useState<{ slug: string; vars: Record<string, string>; version: number } | null>(null);
    const [selectedMCPIds, setSelectedMCPIds] = useState<number[]>([]);

    const [systemPrompt, setSystemPrompt] = useState('');
    const [temperature, setTemperature] = useState('0.7');
    const [maxTokens, setMaxTokens] = useState('2048');
    const [prompt, setPrompt] = useState('');

    const [turns, setTurns] = useState<ChatTurn[]>([]);
    const [comparePrompt, setComparePrompt] = useState('');
    const [compareCards, setCompareCards] = useState<CompareCardState[]>([]);

    const controllersRef = useRef<AbortController[]>([]);
    const [isStreaming, setIsStreaming] = useState(false);

    useEffect(() => {
        if (!selectedKeyId && enabledKeys.length > 0) {
            setSelectedKeyId(String(enabledKeys[0].id));
        }
    }, [enabledKeys, selectedKeyId]);

    useEffect(() => {
        if (preselectedModel.trim()) {
            setModelA(preselectedModel.trim());
            setPreselectedModel('');
        }
    }, [preselectedModel, setPreselectedModel]);

    useEffect(() => {
        if (!modelA && modelNames.length > 0) {
            setModelA(modelNames[0]);
        }
        if (modelNames.length > 0) {
            setCompareModels((prev) =>
                prev.map((val, idx) => val || modelNames[idx % modelNames.length] || modelNames[0]),
            );
        }
    }, [modelA, modelNames]);

    useEffect(() => {
        return () => {
            for (const c of controllersRef.current) c.abort();
        };
    }, []);

    const activeKeyId = Number(selectedKeyId) || enabledKeys[0]?.id || 0;
    const effectiveModelA = modelA || modelNames[0] || '';

    const mcpToolMeta = useMemo(() => {
        const schemas: PlaygroundToolSchema[] = [];
        const lookup = new Map<string, { serverSlug: string; toolName: string }>();
        for (const srv of mcpServers) {
            if (!selectedMCPIds.includes(srv.id) || !srv.enabled) continue;
            for (const tool of srv.tools ?? []) {
                const fnName = `mcp__${srv.slug.replace(/[^a-zA-Z0-9_-]/g, '_')}__${tool.name.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
                lookup.set(fnName, { serverSlug: srv.slug, toolName: tool.name });
                schemas.push({
                    type: 'function',
                    function: {
                        name: fnName,
                        description: `[MCP:${srv.name}] ${tool.description || tool.name}`,
                        parameters: { type: 'object', additionalProperties: true },
                    },
                });
            }
        }
        return { schemas, lookup };
    }, [mcpServers, selectedMCPIds]);

    const handleStop = () => {
        for (const controller of controllersRef.current) {
            controller.abort();
        }
        controllersRef.current = [];
        setIsStreaming(false);
    };

    const handleClear = () => {
        handleStop();
        setTurns([]);
        setComparePrompt('');
        setCompareCards([]);
        setRevealed(false);
        setWinnerSlot(null);
    };

    const parseParams = () => {
        const parsedTemp = parseFloat(temperature);
        const parsedMax = parseInt(maxTokens, 10);
        return {
            temperature: Number.isFinite(parsedTemp) ? Math.min(2, Math.max(0, parsedTemp)) : undefined,
            maxTokens: Number.isFinite(parsedMax) && parsedMax > 0 ? parsedMax : undefined,
        };
    };

    const toggleMCPServer = (id: number) => {
        setSelectedMCPIds((prev) => (prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]));
    };

    const handleApplyPromptTemplate = (tpl: PromptTemplate, vars: Record<string, string>) => {
        setActivePromptRef({ slug: tpl.slug, vars, version: tpl.version });
        if (tpl.default_model && modelNames.includes(tpl.default_model)) {
            setModelA(tpl.default_model);
        }
        if (tpl.system_prompt) {
            setSystemPrompt(tpl.system_prompt);
        }
        if (tpl.temperature !== undefined) {
            setTemperature(String(tpl.temperature));
        }
        if (tpl.max_tokens && tpl.max_tokens > 0) {
            setMaxTokens(String(tpl.max_tokens));
        }
        toast.success(t('prompts.applied', { slug: tpl.slug, version: tpl.version }));
    };

    const addCompareSlot = () => {
        if (compareModels.length >= MAX_COMPARE_MODELS || modelNames.length === 0) return;
        const nextModel = modelNames.find((m) => !compareModels.includes(m)) || modelNames[0];
        setCompareModels((prev) => [...prev, nextModel]);
    };

    const removeCompareSlot = (idx: number) => {
        if (compareModels.length <= MIN_COMPARE_MODELS) return;
        setCompareModels((prev) => prev.filter((_, i) => i !== idx));
    };

    const handleSendSingle = async (text: string) => {
        if (!activeKeyId || (!effectiveModelA && !activePromptRef)) {
            toast.error(t('missingConfig'));
            return;
        }
        const userId = `u-${Date.now()}`;
        const assistantId = `a-${Date.now() + 1}`;
        const history: PlaygroundMessage[] = [];
        if (systemPrompt.trim() && !activePromptRef) {
            history.push({ role: 'system', content: systemPrompt.trim() });
        }
        for (const turn of turns) {
            if (turn.content.trim()) {
                history.push({ role: turn.role, content: turn.content });
            }
        }
        history.push({ role: 'user', content: text });

        setTurns((prev) => [
            ...prev,
            { id: userId, role: 'user', content: text },
            { id: assistantId, role: 'assistant', content: '', streaming: true, toolLogs: [] },
        ]);

        const controller = new AbortController();
        controllersRef.current = [controller];
        setIsStreaming(true);

        const { temperature: tempVal, maxTokens: maxVal } = parseParams();
        const conversation: PlaygroundMessage[] = [...history];
        const accumulatedToolLogs: MCPExecutionLog[] = [];

        for (let round = 0; round < 5; round++) {
            if (controller.signal.aborted) break;
            let roundText = '';
            let roundError = false;
            let roundMetrics: PlaygroundStreamMetrics | undefined;

            await streamPlaygroundChat(
                {
                    apiKeyId: activeKeyId,
                    model: effectiveModelA,
                    messages: conversation,
                    tools: mcpToolMeta.schemas.length > 0 ? mcpToolMeta.schemas : undefined,
                    promptId: round === 0 ? activePromptRef?.slug : undefined,
                    promptVariables: round === 0 ? activePromptRef?.vars : undefined,
                    temperature: tempVal,
                    maxTokens: maxVal,
                },
                {
                    onDelta: (delta, reasoning) => {
                        roundText += delta;
                        setTurns((prev) =>
                            prev.map((item) =>
                                item.id === assistantId
                                    ? {
                                        ...item,
                                        content: item.content + delta,
                                        reasoning: reasoning ? (item.reasoning ?? '') + reasoning : item.reasoning,
                                    }
                                    : item,
                            ),
                        );
                    },
                    onComplete: (metrics) => {
                        roundMetrics = metrics;
                    },
                    onError: (err) => {
                        roundError = true;
                        setTurns((prev) =>
                            prev.map((item) =>
                                item.id === assistantId ? { ...item, streaming: false, error: err.message } : item,
                            ),
                        );
                    },
                },
                controller.signal,
            );

            if (roundError) break;

            const toolCalls = roundMetrics?.toolCalls;
            if (!toolCalls || toolCalls.length === 0 || mcpToolMeta.lookup.size === 0) {
                setTurns((prev) =>
                    prev.map((item) =>
                        item.id === assistantId
                            ? { ...item, streaming: false, metrics: roundMetrics, toolLogs: [...accumulatedToolLogs] }
                            : item,
                    ),
                );
                break;
            }

            conversation.push({
                role: 'assistant',
                content: roundText,
                tool_calls: toolCalls,
            });

            for (const tc of toolCalls) {
                const target = mcpToolMeta.lookup.get(tc.function.name);
                if (!target) {
                    conversation.push({
                        role: 'tool',
                        tool_call_id: tc.id,
                        content: JSON.stringify({ error: `Unknown tool: ${tc.function.name}` }),
                    });
                    continue;
                }
                let parsedArgs: Record<string, unknown> = {};
                try {
                    parsedArgs = tc.function.arguments ? (JSON.parse(tc.function.arguments) as Record<string, unknown>) : {};
                } catch {
                    parsedArgs = {};
                }
                try {
                    const mcpRes = await callPlaygroundMCPTool({
                        apiKeyId: activeKeyId,
                        serverSlug: target.serverSlug,
                        toolName: target.toolName,
                        arguments: parsedArgs,
                    });
                    const outStr = JSON.stringify(mcpRes.result, null, 2);
                    accumulatedToolLogs.push({
                        server: mcpRes.server,
                        toolName: mcpRes.tool_name,
                        arguments: tc.function.arguments || '{}',
                        output: outStr,
                        durationMs: mcpRes.duration_ms,
                        cost: mcpRes.cost,
                    });
                    conversation.push({ role: 'tool', tool_call_id: tc.id, content: outStr });
                } catch (err) {
                    const msg = err instanceof Error ? err.message : String(err);
                    accumulatedToolLogs.push({
                        server: target.serverSlug,
                        toolName: target.toolName,
                        arguments: tc.function.arguments || '{}',
                        output: msg,
                        durationMs: 0,
                        isError: true,
                    });
                    conversation.push({ role: 'tool', tool_call_id: tc.id, content: JSON.stringify({ error: msg }) });
                }
                setTurns((prev) =>
                    prev.map((item) =>
                        item.id === assistantId ? { ...item, toolLogs: [...accumulatedToolLogs] } : item,
                    ),
                );
            }
        }
        setIsStreaming(false);
    };

    const handleSendCompare = async (text: string) => {
        const activeModels = compareModels.map((m) => m.trim() || modelNames[0] || '').filter(Boolean);
        if (!activeKeyId || activeModels.length < MIN_COMPARE_MODELS) {
            toast.error(t('missingConfig'));
            return;
        }
        const messages: PlaygroundMessage[] = [];
        if (systemPrompt.trim() && !activePromptRef) {
            messages.push({ role: 'system', content: systemPrompt.trim() });
        }
        messages.push({ role: 'user', content: text });

        setComparePrompt(text);
        setRevealed(!blindMode);
        setWinnerSlot(null);
        setCompareCards(activeModels.map((model) => ({ model, content: '', reasoning: '', streaming: true })));

        const ctrls = activeModels.map(() => new AbortController());
        controllersRef.current = ctrls;
        setIsStreaming(true);

        const { temperature: tempVal, maxTokens: maxVal } = parseParams();

        const runSide = (slot: number, modelName: string, signal: AbortSignal) =>
            streamPlaygroundChat(
                {
                    apiKeyId: activeKeyId,
                    model: modelName,
                    messages,
                    promptId: activePromptRef?.slug,
                    promptVariables: activePromptRef?.vars,
                    temperature: tempVal,
                    maxTokens: maxVal,
                },
                {
                    onDelta: (delta, reasoning) => {
                        setCompareCards((prev) =>
                            prev.map((cur, i) =>
                                i === slot
                                    ? {
                                        ...cur,
                                        content: cur.content + delta,
                                        reasoning: reasoning ? cur.reasoning + reasoning : cur.reasoning,
                                    }
                                    : cur,
                            ),
                        );
                    },
                    onComplete: (metrics) => {
                        setCompareCards((prev) =>
                            prev.map((cur, i) => (i === slot ? { ...cur, streaming: false, metrics } : cur)),
                        );
                    },
                    onError: (err) => {
                        setCompareCards((prev) =>
                            prev.map((cur, i) => (i === slot ? { ...cur, streaming: false, error: err.message } : cur)),
                        );
                    },
                },
                signal,
            );

        await Promise.all(activeModels.map((m, idx) => runSide(idx, m, ctrls[idx].signal)));
        setIsStreaming(false);
    };

    const handleSubmit = async (event: React.FormEvent) => {
        event.preventDefault();
        const text = prompt.trim();
        if (!text || isStreaming) return;
        setPrompt('');
        if (mode === 'compare') {
            await handleSendCompare(text);
        } else {
            await handleSendSingle(text);
        }
    };

    const arenaStats = useMemo(() => {
        const ttfts = compareCards.map((c) => c.metrics?.firstTokenMs).filter((v): v is number => v !== undefined);
        const tpss = compareCards.map((c) => c.metrics?.tokensPerSec).filter((v): v is number => v !== undefined);
        const costs = compareCards.map((c) => c.metrics?.estimatedCost).filter((v): v is number => v !== undefined);
        return {
            minTTFT: ttfts.length > 1 ? Math.min(...ttfts) : undefined,
            maxTPS: tpss.length > 1 ? Math.max(...tpss) : undefined,
            minCost: costs.length > 1 ? Math.min(...costs) : undefined,
        };
    }, [compareCards]);

    if (enabledKeys.length === 0) {
        return (
            <div className="flex h-full items-center justify-center p-4">
                <div className="max-w-md space-y-4 rounded-3xl border border-border bg-card p-6 text-center">
                    <div className="mx-auto flex size-12 items-center justify-center rounded-2xl bg-primary/10 text-primary">
                        <KeyRound className="size-6" />
                    </div>
                    <h2 className="text-lg font-semibold text-card-foreground">{t('noKeyTitle')}</h2>
                    <p className="text-sm text-muted-foreground">{t('noKeyDesc')}</p>
                    <Button className="rounded-xl" onClick={() => setCurrentPage('apikey')}>
                        {t('goToApiKey')}
                    </Button>
                </div>
            </div>
        );
    }

    const maskModels = blindMode && !revealed;

    return (
        <div className="flex h-full min-h-0 flex-col gap-3 pb-2">
            {/* Top Controls */}
            <div className="flex flex-wrap items-center gap-2 rounded-3xl border border-border bg-card p-3">
                <Tabs value={mode} onValueChange={(value) => setMode(value as 'single' | 'compare')}>
                    <TabsList className="rounded-2xl bg-muted p-1">
                        <TabsTrigger value="single" className="rounded-xl text-xs">
                            {t('mode.single')}
                        </TabsTrigger>
                        <TabsTrigger value="compare" className="rounded-xl text-xs">
                            {t('mode.compare')}
                        </TabsTrigger>
                    </TabsList>
                </Tabs>

                <Select value={String(activeKeyId)} onValueChange={setSelectedKeyId}>
                    <SelectTrigger className="h-9 w-full rounded-xl text-xs sm:w-40">
                        <SelectValue placeholder={t('selectKey')} />
                    </SelectTrigger>
                    <SelectContent>
                        {enabledKeys.map((k) => (
                            <SelectItem key={k.id} value={String(k.id)} className="text-xs">
                                {k.name}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>

                {mode === 'single' ? (
                    <Select value={effectiveModelA} onValueChange={setModelA}>
                        <SelectTrigger className="h-9 w-full rounded-xl text-xs sm:w-48">
                            <SelectValue placeholder={t('selectModel')} />
                        </SelectTrigger>
                        <SelectContent>
                            {modelNames.map((name) => (
                                <SelectItem key={name} value={name} className="text-xs">
                                    {name}
                                </SelectItem>
                            ))}
                        </SelectContent>
                    </Select>
                ) : (
                    <div className="flex flex-wrap items-center gap-1.5">
                        {compareModels.map((val, idx) => (
                            <div key={idx} className="flex items-center gap-1">
                                <Badge variant="outline" className="h-6 px-1.5 text-[10px]">
                                    {SLOT_LABELS[idx]}
                                </Badge>
                                <Select
                                    value={val}
                                    onValueChange={(next) =>
                                        setCompareModels((prev) => prev.map((m, i) => (i === idx ? next : m)))
                                    }
                                >
                                    <SelectTrigger className="h-9 w-36 rounded-xl text-xs">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        {modelNames.map((name) => (
                                            <SelectItem key={name} value={name} className="text-xs">
                                                {maskModels ? '••••••' : name}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                                {compareModels.length > MIN_COMPARE_MODELS && (
                                    <button
                                        type="button"
                                        onClick={() => removeCompareSlot(idx)}
                                        className="rounded-lg p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
                                    >
                                        <X className="size-3.5" />
                                    </button>
                                )}
                            </div>
                        ))}
                        {compareModels.length < MAX_COMPARE_MODELS && (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                className="h-9 rounded-xl text-xs"
                                onClick={addCompareSlot}
                            >
                                <Plus className="size-3.5" />
                                {t('arena.addModel')}
                            </Button>
                        )}
                        <label className="ml-1 flex items-center gap-1.5 text-xs text-muted-foreground">
                            <Switch checked={blindMode} onCheckedChange={(v) => { setBlindMode(v); setRevealed(!v); }} />
                            {t('arena.blindMode')}
                        </label>
                        {blindMode && !revealed && compareCards.length > 0 && (
                            <Button
                                type="button"
                                size="sm"
                                variant="secondary"
                                className="h-9 rounded-xl text-xs"
                                onClick={() => setRevealed(true)}
                            >
                                <Eye className="size-3.5" />
                                {t('arena.reveal')}
                            </Button>
                        )}
                    </div>
                )}

                <div className="ml-auto flex items-center gap-1.5">
                    {activePromptRef && (
                        <Badge variant="secondary" className="gap-1 font-mono text-[11px]">
                            {activePromptRef.slug}@v{activePromptRef.version}
                            <button type="button" onClick={() => setActivePromptRef(null)} className="ml-0.5 hover:text-destructive">
                                <X className="size-3" />
                            </button>
                        </Badge>
                    )}
                    <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="h-9 rounded-xl text-xs"
                        onClick={() => setPromptStudioOpen(true)}
                    >
                        <BookText className="size-3.5" />
                        {t('prompts.openBtn')}
                    </Button>
                    <Button
                        type="button"
                        variant={showParams ? 'secondary' : 'outline'}
                        size="sm"
                        className="h-9 rounded-xl text-xs"
                        onClick={() => setShowParams((prev) => !prev)}
                    >
                        <SlidersHorizontal className="size-3.5" />
                        {t('params')}
                    </Button>
                    <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="h-9 rounded-xl text-xs"
                        onClick={handleClear}
                    >
                        <Trash2 className="size-3.5" />
                        {t('clear')}
                    </Button>
                </div>
            </div>

            {/* Collapsible Parameters + MCP Tools */}
            {showParams && (
                <div className="space-y-3 rounded-3xl border border-border bg-card p-4">
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
                        <div className="space-y-1.5 sm:col-span-2">
                            <Label className="text-xs">{t('systemPrompt')}</Label>
                            <Input
                                value={systemPrompt}
                                onChange={(e) => setSystemPrompt(e.target.value)}
                                placeholder={t('systemPromptPlaceholder')}
                                className="h-9 rounded-xl text-xs"
                            />
                        </div>
                        <div className="space-y-1.5">
                            <Label className="text-xs">{t('temperature')}</Label>
                            <Input
                                type="number"
                                step="0.1"
                                min="0"
                                max="2"
                                value={temperature}
                                onChange={(e) => setTemperature(e.target.value)}
                                className="h-9 rounded-xl text-xs"
                            />
                        </div>
                        <div className="space-y-1.5">
                            <Label className="text-xs">{t('maxTokens')}</Label>
                            <Input
                                type="number"
                                min="1"
                                step="256"
                                value={maxTokens}
                                onChange={(e) => setMaxTokens(e.target.value)}
                                className="h-9 rounded-xl text-xs"
                            />
                        </div>
                    </div>
                    {mcpServers.length > 0 && mode === 'single' && (
                        <div className="space-y-1.5 border-t border-border/60 pt-3">
                            <div className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
                                <Plug className="size-3.5 text-primary" />
                                {t('mcp.title')}
                            </div>
                            <div className="flex flex-wrap gap-1.5">
                                {mcpServers.filter((s) => s.enabled).map((srv) => {
                                    const active = selectedMCPIds.includes(srv.id);
                                    return (
                                        <button
                                            key={srv.id}
                                            type="button"
                                            onClick={() => toggleMCPServer(srv.id)}
                                            className={cn(
                                                'rounded-xl border px-2.5 py-1 text-xs transition-colors',
                                                active
                                                    ? 'border-primary bg-primary/10 font-medium text-primary'
                                                    : 'border-border bg-muted/30 text-muted-foreground hover:text-foreground',
                                            )}
                                        >
                                            {srv.name} ({srv.tools?.length ?? 0})
                                        </button>
                                    );
                                })}
                            </div>
                        </div>
                    )}
                </div>
            )}

            {/* Main Output Area */}
            <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain rounded-3xl border border-border bg-card p-4">
                {mode === 'single' ? (
                    turns.length === 0 ? (
                        <div className="flex h-full flex-col items-center justify-center gap-2 text-center text-muted-foreground">
                            <FlaskConical className="size-8 text-primary/60" />
                            <p className="text-sm font-medium text-foreground">{t('emptyTitle')}</p>
                            <p className="max-w-md text-xs">{t('emptyDesc')}</p>
                        </div>
                    ) : (
                        <div className="space-y-4">
                            {turns.map((turn) => (
                                <div
                                    key={turn.id}
                                    className={cn(
                                        'rounded-2xl border p-3.5 text-sm',
                                        turn.role === 'user'
                                            ? 'ml-auto max-w-[85%] border-primary/20 bg-primary/10 text-foreground'
                                            : 'border-border bg-muted/35 text-foreground',
                                    )}
                                >
                                    <div className="mb-1.5 flex items-center gap-2 text-xs font-medium text-muted-foreground">
                                        <span>{turn.role === 'user' ? t('roleUser') : effectiveModelA}</span>
                                        {turn.streaming && <Loader2 className="size-3 animate-spin text-primary" />}
                                    </div>
                                    {turn.toolLogs && turn.toolLogs.length > 0 && (
                                        <div className="mb-2 space-y-1.5">
                                            {turn.toolLogs.map((log, i) => (
                                                <details
                                                    key={i}
                                                    className={cn(
                                                        'rounded-xl border p-2 text-xs',
                                                        log.isError
                                                            ? 'border-destructive/30 bg-destructive/5'
                                                            : 'border-primary/20 bg-background/70',
                                                    )}
                                                >
                                                    <summary className="flex cursor-pointer items-center justify-between font-mono text-[11px]">
                                                        <span>
                                                            MCP {log.server}/{log.toolName}
                                                        </span>
                                                        <span className="text-muted-foreground">
                                                            {log.durationMs}ms{log.cost ? ` · $${log.cost}` : ''}
                                                        </span>
                                                    </summary>
                                                    <pre className="mt-1.5 overflow-x-auto whitespace-pre-wrap font-mono text-[11px] text-muted-foreground">
                                                        {`args: ${log.arguments}\nresult: ${log.output}`}
                                                    </pre>
                                                </details>
                                            ))}
                                        </div>
                                    )}
                                    {turn.reasoning && (
                                        <details className="mb-2 rounded-xl border border-border/60 bg-background/60 p-2 text-xs text-muted-foreground">
                                            <summary className="cursor-pointer font-medium">{t('reasoning')}</summary>
                                            <pre className="mt-1.5 whitespace-pre-wrap font-mono text-[11px] leading-relaxed">
                                                {turn.reasoning}
                                            </pre>
                                        </details>
                                    )}
                                    {turn.error ? (
                                        <p className="whitespace-pre-wrap text-xs text-destructive">{turn.error}</p>
                                    ) : (
                                        <div className="whitespace-pre-wrap break-words leading-relaxed">
                                            {turn.content || (turn.streaming ? '...' : '')}
                                        </div>
                                    )}
                                    <MetricsRow metrics={turn.metrics} />
                                </div>
                            ))}
                        </div>
                    )
                ) : !comparePrompt && compareCards.length === 0 ? (
                    <div className="flex h-full flex-col items-center justify-center gap-2 text-center text-muted-foreground">
                        <Sparkles className="size-8 text-primary/60" />
                        <p className="text-sm font-medium text-foreground">{t('compareEmptyTitle')}</p>
                        <p className="max-w-md text-xs">{t('compareEmptyDesc')}</p>
                    </div>
                ) : (
                    <div className="space-y-4">
                        {comparePrompt && (
                            <div className="rounded-2xl border border-primary/20 bg-primary/10 px-4 py-2.5 text-sm text-foreground">
                                <span className="mr-2 text-xs font-semibold text-primary">{t('roleUser')}:</span>
                                <span className="whitespace-pre-wrap">{comparePrompt}</span>
                            </div>
                        )}
                        <div
                            className={cn(
                                'grid grid-cols-1 gap-4',
                                compareCards.length >= 3 ? 'lg:grid-cols-2 2xl:grid-cols-4' : 'lg:grid-cols-2',
                            )}
                        >
                            {compareCards.map((card, idx) => (
                                <div
                                    key={idx}
                                    className={cn(
                                        'flex flex-col rounded-2xl border bg-muted/30 p-4 transition-colors',
                                        winnerSlot === idx ? 'border-primary ring-1 ring-primary/40' : 'border-border',
                                    )}
                                >
                                    <div className="mb-2 flex items-center justify-between gap-2 border-b border-border/70 pb-2">
                                        <div className="flex items-center gap-2">
                                            <Badge variant="outline" className="text-[11px]">
                                                {SLOT_LABELS[idx] ?? idx + 1}
                                            </Badge>
                                            <span className="flex items-center gap-1.5 text-sm font-semibold text-foreground">
                                                {maskModels ? (
                                                    <>
                                                        <EyeOff className="size-3.5 text-muted-foreground" />
                                                        {t('arena.hiddenModel', { slot: SLOT_LABELS[idx] ?? idx + 1 })}
                                                    </>
                                                ) : (
                                                    card.model
                                                )}
                                            </span>
                                        </div>
                                        <div className="flex items-center gap-1.5">
                                            {card.streaming && <Loader2 className="size-4 animate-spin text-primary" />}
                                            {!card.streaming && !card.error && (
                                                <Button
                                                    type="button"
                                                    size="sm"
                                                    variant={winnerSlot === idx ? 'default' : 'ghost'}
                                                    className="h-6 rounded-lg px-2 text-[11px]"
                                                    onClick={() => {
                                                        setWinnerSlot(idx);
                                                        if (blindMode) setRevealed(true);
                                                    }}
                                                >
                                                    {t('arena.vote')}
                                                </Button>
                                            )}
                                        </div>
                                    </div>
                                    {card.reasoning && (
                                        <details className="mb-2 rounded-xl border border-border/60 bg-background/60 p-2 text-xs text-muted-foreground">
                                            <summary className="cursor-pointer font-medium">{t('reasoning')}</summary>
                                            <pre className="mt-1.5 whitespace-pre-wrap font-mono text-[11px]">
                                                {card.reasoning}
                                            </pre>
                                        </details>
                                    )}
                                    {card.error ? (
                                        <p className="whitespace-pre-wrap text-xs text-destructive">{card.error}</p>
                                    ) : (
                                        <div className="min-h-[140px] flex-1 whitespace-pre-wrap break-words text-sm leading-relaxed text-foreground">
                                            {card.content || (card.streaming ? '...' : '')}
                                        </div>
                                    )}
                                    <MetricsRow
                                        metrics={card.metrics}
                                        bestTTFT={
                                            arenaStats.minTTFT !== undefined &&
                                            card.metrics?.firstTokenMs === arenaStats.minTTFT
                                        }
                                        bestTPS={
                                            arenaStats.maxTPS !== undefined &&
                                            card.metrics?.tokensPerSec === arenaStats.maxTPS
                                        }
                                        bestCost={
                                            arenaStats.minCost !== undefined &&
                                            card.metrics?.estimatedCost === arenaStats.minCost
                                        }
                                    />
                                </div>
                            ))}
                        </div>
                    </div>
                )}
            </div>

            {/* Prompt Composer */}
            <form onSubmit={(e) => void handleSubmit(e)} className="flex items-end gap-2 rounded-3xl border border-border bg-card p-3">
                <textarea
                    rows={2}
                    value={prompt}
                    onChange={(e) => setPrompt(e.target.value)}
                    onKeyDown={(e) => {
                        if (e.key === 'Enter' && !e.shiftKey) {
                            e.preventDefault();
                            void handleSubmit(e);
                        }
                    }}
                    placeholder={t('promptPlaceholder')}
                    disabled={isStreaming}
                    className="max-h-40 min-h-[44px] flex-1 resize-none rounded-2xl border border-input bg-background/70 px-3.5 py-2.5 text-sm text-foreground outline-hidden focus:ring-2 focus:ring-ring"
                />
                {isStreaming ? (
                    <Button type="button" variant="destructive" className="h-11 rounded-2xl px-4" onClick={handleStop}>
                        <Square className="size-4" />
                        {t('stop')}
                    </Button>
                ) : (
                    <Button
                        type="submit"
                        disabled={!prompt.trim() || modelNames.length === 0}
                        className="h-11 rounded-2xl px-4"
                    >
                        <ArrowUp className="size-4" />
                        {t('send')}
                    </Button>
                )}
            </form>

            <PromptStudioDialog
                open={promptStudioOpen}
                onOpenChange={setPromptStudioOpen}
                activeModel={effectiveModelA}
                onApply={handleApplyPromptTemplate}
            />
        </div>
    );
}

export default Playground;

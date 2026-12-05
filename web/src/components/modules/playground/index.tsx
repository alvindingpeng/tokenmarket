import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { ArrowUp, FlaskConical, KeyRound, Loader2, SlidersHorizontal, Sparkles, Square, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { useAPIKeyList } from '@/api/apikey';
import { useGroupList } from '@/api/group';
import { streamPlaygroundChat, type PlaygroundMessage, type PlaygroundStreamMetrics } from '@/api/playground';
import { useAppStore } from '@/stores/app';
import { usePlaygroundStore } from '@/stores/playground';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';

type ChatTurn = {
    id: string;
    role: 'user' | 'assistant';
    content: string;
    reasoning?: string;
    error?: string;
    streaming?: boolean;
    metrics?: PlaygroundStreamMetrics;
};

type CompareCardState = {
    model: string;
    content: string;
    reasoning: string;
    error?: string;
    streaming: boolean;
    metrics?: PlaygroundStreamMetrics;
};

function MetricsRow({ metrics }: { metrics?: PlaygroundStreamMetrics }) {
    const t = useTranslations('playground');
    if (!metrics) return null;
    return (
        <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground tabular-nums">
            {metrics.firstTokenMs !== undefined && (
                <span className="rounded-md bg-muted/70 px-1.5 py-0.5">
                    {t('metrics.ttft')}: {metrics.firstTokenMs}ms
                </span>
            )}
            <span className="rounded-md bg-muted/70 px-1.5 py-0.5">
                {t('metrics.duration')}: {(metrics.durationMs / 1000).toFixed(2)}s
            </span>
            {metrics.tokensPerSec !== undefined && (
                <span className="rounded-md bg-emerald-500/10 px-1.5 py-0.5 text-emerald-600 dark:text-emerald-400">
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
    const [modelB, setModelB] = useState<string>('');
    const [showParams, setShowParams] = useState(false);
    const [systemPrompt, setSystemPrompt] = useState('');
    const [temperature, setTemperature] = useState('0.7');
    const [maxTokens, setMaxTokens] = useState('2048');
    const [prompt, setPrompt] = useState('');

    const [turns, setTurns] = useState<ChatTurn[]>([]);
    const [comparePrompt, setComparePrompt] = useState('');
    const [compareCards, setCompareCards] = useState<[CompareCardState | null, CompareCardState | null]>([null, null]);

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
        if (!modelB && modelNames.length > 1) {
            setModelB(modelNames[1]);
        } else if (!modelB && modelNames.length === 1) {
            setModelB(modelNames[0]);
        }
    }, [modelA, modelB, modelNames]);

    useEffect(() => {
        return () => {
            for (const c of controllersRef.current) c.abort();
        };
    }, []);

    const activeKeyId = Number(selectedKeyId) || enabledKeys[0]?.id || 0;
    const effectiveModelA = modelA || modelNames[0] || '';
    const effectiveModelB = modelB || modelNames[1] || modelNames[0] || '';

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
        setCompareCards([null, null]);
    };

    const parseParams = () => {
        const parsedTemp = parseFloat(temperature);
        const parsedMax = parseInt(maxTokens, 10);
        return {
            temperature: Number.isFinite(parsedTemp) ? Math.min(2, Math.max(0, parsedTemp)) : undefined,
            maxTokens: Number.isFinite(parsedMax) && parsedMax > 0 ? parsedMax : undefined,
        };
    };

    const handleSendSingle = async (text: string) => {
        if (!activeKeyId || !effectiveModelA) {
            toast.error(t('missingConfig'));
            return;
        }
        const userId = `u-${Date.now()}`;
        const assistantId = `a-${Date.now() + 1}`;
        const history: PlaygroundMessage[] = [];
        if (systemPrompt.trim()) {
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
            { id: assistantId, role: 'assistant', content: '', streaming: true },
        ]);

        const controller = new AbortController();
        controllersRef.current = [controller];
        setIsStreaming(true);

        const { temperature: tempVal, maxTokens: maxVal } = parseParams();

        await streamPlaygroundChat(
            {
                apiKeyId: activeKeyId,
                model: effectiveModelA,
                messages: history,
                temperature: tempVal,
                maxTokens: maxVal,
            },
            {
                onDelta: (delta, reasoning) => {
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
                    setTurns((prev) =>
                        prev.map((item) =>
                            item.id === assistantId ? { ...item, streaming: false, metrics } : item,
                        ),
                    );
                    setIsStreaming(false);
                },
                onError: (err) => {
                    setTurns((prev) =>
                        prev.map((item) =>
                            item.id === assistantId ? { ...item, streaming: false, error: err.message } : item,
                        ),
                    );
                    setIsStreaming(false);
                },
            },
            controller.signal,
        );
    };

    const handleSendCompare = async (text: string) => {
        if (!activeKeyId || !effectiveModelA || !effectiveModelB) {
            toast.error(t('missingConfig'));
            return;
        }
        const messages: PlaygroundMessage[] = [];
        if (systemPrompt.trim()) messages.push({ role: 'system', content: systemPrompt.trim() });
        messages.push({ role: 'user', content: text });

        setComparePrompt(text);
        setCompareCards([
            { model: effectiveModelA, content: '', reasoning: '', streaming: true },
            { model: effectiveModelB, content: '', reasoning: '', streaming: true },
        ]);

        const ctrlA = new AbortController();
        const ctrlB = new AbortController();
        controllersRef.current = [ctrlA, ctrlB];
        setIsStreaming(true);

        const { temperature: tempVal, maxTokens: maxVal } = parseParams();

        const runSide = (slot: 0 | 1, modelName: string, signal: AbortSignal) =>
            streamPlaygroundChat(
                {
                    apiKeyId: activeKeyId,
                    model: modelName,
                    messages,
                    temperature: tempVal,
                    maxTokens: maxVal,
                },
                {
                    onDelta: (delta, reasoning) => {
                        setCompareCards((prev) => {
                            const next: [CompareCardState | null, CompareCardState | null] = [...prev];
                            const cur = next[slot];
                            if (!cur) return prev;
                            next[slot] = {
                                ...cur,
                                content: cur.content + delta,
                                reasoning: reasoning ? cur.reasoning + reasoning : cur.reasoning,
                            };
                            return next;
                        });
                    },
                    onComplete: (metrics) => {
                        setCompareCards((prev) => {
                            const next: [CompareCardState | null, CompareCardState | null] = [...prev];
                            const cur = next[slot];
                            if (!cur) return prev;
                            next[slot] = { ...cur, streaming: false, metrics };
                            return next;
                        });
                    },
                    onError: (err) => {
                        setCompareCards((prev) => {
                            const next: [CompareCardState | null, CompareCardState | null] = [...prev];
                            const cur = next[slot];
                            if (!cur) return prev;
                            next[slot] = { ...cur, streaming: false, error: err.message };
                            return next;
                        });
                    },
                },
                signal,
            );

        await Promise.all([
            runSide(0, effectiveModelA, ctrlA.signal),
            runSide(1, effectiveModelB, ctrlB.signal),
        ]);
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
                    <SelectTrigger className="h-9 w-full rounded-xl text-xs sm:w-44">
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

                <Select value={effectiveModelA} onValueChange={setModelA}>
                    <SelectTrigger className="h-9 w-full rounded-xl text-xs sm:w-52">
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

                {mode === 'compare' && (
                    <>
                        <span className="text-xs font-semibold text-muted-foreground">VS</span>
                        <Select value={effectiveModelB} onValueChange={setModelB}>
                            <SelectTrigger className="h-9 w-full rounded-xl text-xs sm:w-52">
                                <SelectValue placeholder={t('selectModelB')} />
                            </SelectTrigger>
                            <SelectContent>
                                {modelNames.map((name) => (
                                    <SelectItem key={name} value={name} className="text-xs">
                                        {name}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </>
                )}

                <div className="ml-auto flex items-center gap-1.5">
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

            {/* Collapsible Parameters */}
            {showParams && (
                <div className="grid grid-cols-1 gap-3 rounded-3xl border border-border bg-card p-4 sm:grid-cols-4">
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
                ) : !comparePrompt && !compareCards[0] ? (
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
                        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                            {compareCards.map((card, idx) =>
                                card ? (
                                    <div key={idx} className="flex flex-col rounded-2xl border border-border bg-muted/30 p-4">
                                        <div className="mb-2 flex items-center justify-between gap-2 border-b border-border/70 pb-2">
                                            <div className="flex items-center gap-2">
                                                <Badge variant="outline" className="text-[11px]">
                                                    {idx === 0 ? 'A' : 'B'}
                                                </Badge>
                                                <span className="text-sm font-semibold text-foreground">{card.model}</span>
                                            </div>
                                            {card.streaming && <Loader2 className="size-4 animate-spin text-primary" />}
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
                                            <div className="min-h-[140px] whitespace-pre-wrap break-words text-sm leading-relaxed text-foreground">
                                                {card.content || (card.streaming ? '...' : '')}
                                            </div>
                                        )}
                                        <MetricsRow metrics={card.metrics} />
                                    </div>
                                ) : null,
                            )}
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
        </div>
    );
}

export default Playground;

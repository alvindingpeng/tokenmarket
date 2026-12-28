import { Fragment, useState } from 'react';
import { useTranslations } from 'use-intl';
import { Check, ChevronDown, ChevronRight, Copy, Loader2, Terminal, Trophy } from 'lucide-react';
import { toast } from 'sonner';
import { useLeaderboard, type LeaderboardModel, type LeaderboardSort } from '@/api/leaderboard';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';

function formatPrice(val: number, cur?: string) {
    if (!val || val <= 0) return '—';
    return `${cur && cur !== 'USD' ? cur + ' ' : '$'}${val.toFixed(val < 1 ? 4 : 2)}`;
}

function buildSnippets(modelName: string) {
    const origin = typeof window !== 'undefined' ? window.location.origin : 'https://your-gateway.example';
    return {
        claude: `export ANTHROPIC_BASE_URL="${origin}"\nexport ANTHROPIC_AUTH_TOKEN="<YOUR_API_KEY>"\nexport ANTHROPIC_MODEL="${modelName}"\nclaude`,
        codex: `export OPENAI_BASE_URL="${origin}/v1"\nexport OPENAI_API_KEY="<YOUR_API_KEY>"\ncodex --model "${modelName}"`,
        cursor: `{\n  "openaiBaseUrl": "${origin}/v1",\n  "openaiApiKey": "<YOUR_API_KEY>",\n  "model": "${modelName}"\n}`,
    };
}

export function LeaderboardView() {
    const t = useTranslations('market');
    const [q, setQ] = useState('');
    const [sort, setSort] = useState<LeaderboardSort>('requests');
    const [expanded, setExpanded] = useState<string | null>(null);
    const [setupModel, setSetupModel] = useState<LeaderboardModel | null>(null);
    const [copiedKey, setCopiedKey] = useState<string | null>(null);

    const { data, isLoading } = useLeaderboard(q, sort);
    const models = data?.models ?? [];

    const copyText = async (key: string, text: string) => {
        try {
            await navigator.clipboard.writeText(text);
            setCopiedKey(key);
            toast.success(t('leaderboard.copied'));
            setTimeout(() => setCopiedKey(null), 1500);
        } catch {
            toast.error(t('leaderboard.copyFailed'));
        }
    };

    const sortTabs: { key: LeaderboardSort; label: string }[] = [
        { key: 'requests', label: t('leaderboard.sortRequests') },
        { key: 'price', label: t('leaderboard.sortPrice') },
        { key: 'latency', label: t('leaderboard.sortLatency') },
        { key: 'uptime', label: t('leaderboard.sortUptime') },
    ];

    return (
        <div className="flex h-full min-h-0 flex-col gap-3">
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                    <Trophy className="size-4 text-amber-500" />
                    <Input
                        value={q}
                        onChange={(e) => setQ(e.target.value)}
                        placeholder={t('leaderboard.searchPlaceholder')}
                        className="h-8 w-56 rounded-xl text-xs"
                    />
                </div>
                <div className="flex flex-wrap items-center gap-1 rounded-xl border border-border bg-muted/40 p-1">
                    {sortTabs.map((tab) => (
                        <button
                            key={tab.key}
                            type="button"
                            onClick={() => setSort(tab.key)}
                            className={`rounded-lg px-2.5 py-1 text-xs font-medium transition-colors ${
                                sort === tab.key ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'
                            }`}
                        >
                            {tab.label}
                        </button>
                    ))}
                </div>
            </div>

            <div className="min-h-0 flex-1 overflow-auto rounded-2xl border border-border bg-card">
                {isLoading ? (
                    <div className="flex items-center justify-center py-16 text-muted-foreground">
                        <Loader2 className="size-5 animate-spin" />
                    </div>
                ) : (
                    <table className="w-full text-left text-xs">
                        <thead className="sticky top-0 bg-muted/70 text-muted-foreground backdrop-blur">
                            <tr>
                                <th className="px-3 py-2.5 font-medium">{t('leaderboard.colModel')}</th>
                                <th className="px-3 py-2.5 text-right font-medium">{t('leaderboard.colPrice')}</th>
                                <th className="px-3 py-2.5 text-right font-medium">{t('leaderboard.colLatency')}</th>
                                <th className="px-3 py-2.5 text-right font-medium">{t('leaderboard.colUptime')}</th>
                                <th className="px-3 py-2.5 text-right font-medium">{t('leaderboard.colRequests')}</th>
                                <th className="px-3 py-2.5 text-right font-medium">{t('leaderboard.colAction')}</th>
                            </tr>
                        </thead>
                        <tbody className="divide-y divide-border/60">
                            {models.map((m) => {
                                const isOpen = expanded === m.name;
                                return (
                                    <Fragment key={m.name}>
                                        <tr className="hover:bg-muted/30">
                                            <td className="px-3 py-2.5">
                                                <button
                                                    type="button"
                                                    onClick={() => setExpanded(isOpen ? null : m.name)}
                                                    className="flex items-center gap-1.5 text-left font-medium"
                                                >
                                                    {isOpen ? <ChevronDown className="size-3.5 text-muted-foreground" /> : <ChevronRight className="size-3.5 text-muted-foreground" />}
                                                    <span>{m.name}</span>
                                                    <Badge variant="outline" className="text-[10px]">{m.provider_count}</Badge>
                                                </button>
                                            </td>
                                            <td className="px-3 py-2.5 text-right tabular-nums">
                                                {formatPrice(m.min_input_price, m.price_currency)} / {formatPrice(m.min_output_price, m.price_currency)}
                                            </td>
                                            <td className="px-3 py-2.5 text-right tabular-nums">
                                                {m.avg_latency_ms > 0 ? `${Math.round(m.avg_latency_ms)} ms` : '—'}
                                            </td>
                                            <td className="px-3 py-2.5 text-right tabular-nums">
                                                {m.metrics_source === 'live' || m.metrics_source === 'daily'
                                                    ? `${(m.uptime_7d * 100).toFixed(1)}%`
                                                    : '—'}
                                            </td>
                                            <td className="px-3 py-2.5 text-right tabular-nums">{m.requests_7d}</td>
                                            <td className="px-3 py-2.5 text-right">
                                                <Button size="sm" variant="outline" className="h-7 rounded-lg px-2 text-[11px]" onClick={() => setSetupModel(m)}>
                                                    <Terminal className="size-3" />
                                                    {t('leaderboard.quickSetup')}
                                                </Button>
                                            </td>
                                        </tr>
                                        {isOpen && m.providers.map((p, idx) => (
                                            <tr key={`${m.name}-${p.channel_code}-${idx}`} className="bg-muted/20 text-[11px] text-muted-foreground">
                                                <td className="py-1.5 pl-9 pr-3">
                                                    {p.channel_code || `#${idx + 1}`}{' '}
                                                    <Badge variant={p.available ? 'secondary' : 'outline'} className="ml-1 text-[10px]">
                                                        {p.available ? t('leaderboard.online') : t('leaderboard.offline')}
                                                    </Badge>
                                                </td>
                                                <td className="px-3 py-1.5 text-right tabular-nums">
                                                    {formatPrice(p.input_price, p.price_currency)} / {formatPrice(p.output_price, p.price_currency)}
                                                </td>
                                                <td className="px-3 py-1.5 text-right tabular-nums">
                                                    {p.latency_ms > 0 ? `${Math.round(p.latency_ms)} ms` : '—'}
                                                </td>
                                                <td className="px-3 py-1.5 text-right tabular-nums">
                                                    {p.metrics_source === 'live' || p.metrics_source === 'daily'
                                                        ? `${(p.uptime_7d * 100).toFixed(1)}%`
                                                        : '—'}
                                                </td>
                                                <td className="px-3 py-1.5 text-right tabular-nums">{p.samples}</td>
                                                <td />
                                            </tr>
                                        ))}
                                    </Fragment>
                                );
                            })}
                        </tbody>
                    </table>
                )}
            </div>

            {setupModel && (() => {
                const snippets = buildSnippets(setupModel.name);
                return (
                    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4" onClick={() => setSetupModel(null)}>
                        <div className="w-full max-w-lg space-y-3 rounded-2xl border border-border bg-card p-5 shadow-xl" onClick={(e) => e.stopPropagation()}>
                            <div className="flex items-center justify-between">
                                <h3 className="text-sm font-bold">{t('leaderboard.setupTitle', { model: setupModel.name })}</h3>
                                <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => setSetupModel(null)}>×</Button>
                            </div>
                            {(['claude', 'codex', 'cursor'] as const).map((tool) => (
                                <div key={tool} className="space-y-1">
                                    <div className="flex items-center justify-between text-xs font-medium">
                                        <span>{tool === 'claude' ? 'Claude Code' : tool === 'codex' ? 'Codex CLI' : 'Cursor'}</span>
                                        <Button
                                            size="sm"
                                            variant="ghost"
                                            className="h-6 px-2 text-[11px]"
                                            onClick={() => void copyText(tool, snippets[tool])}
                                        >
                                            {copiedKey === tool ? <Check className="size-3 text-emerald-500" /> : <Copy className="size-3" />}
                                            {t('leaderboard.copy')}
                                        </Button>
                                    </div>
                                    <pre className="overflow-x-auto rounded-xl bg-muted/60 p-2.5 text-[11px]">{snippets[tool]}</pre>
                                </div>
                            ))}
                        </div>
                    </div>
                );
            })()}
        </div>
    );
}

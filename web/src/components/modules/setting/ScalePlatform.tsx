import { useEffect, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { Activity, Blocks, Copy, Database, FlaskConical, Layers, Loader2, Plus, RefreshCw, Trash2, Zap } from 'lucide-react';
import { toast } from 'sonner';
import { SettingKey, useSetSetting, useSettingList } from '@/api/setting';
import {
    useAdminMCPServers,
    useCacheStats,
    useClearCache,
    useClusterStatus,
    useCreateMCPServer,
    useDeleteMCPServer,
    useMCPCallLogs,
    useObservabilityStats,
    useSyncMCPTools,
    useTestObservability,
} from '@/api/platform-p3';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { formatAmount } from '@/lib/format';

const TOKEN_CONFIGURED = '__configured__';

export function SettingScalePlatform() {
    const t = useTranslations('setting.scalePlatform');
    const { data: settings } = useSettingList();
    const setSetting = useSetSetting();
    const initialized = useRef(false);

    const clusterQ = useClusterStatus();
    const cacheQ = useCacheStats();
    const clearCache = useClearCache();
    const obsQ = useObservabilityStats();
    const testObs = useTestObservability();
    const mcpQ = useAdminMCPServers();
    const createMCP = useCreateMCPServer();
    const deleteMCP = useDeleteMCPServer();
    const syncMCP = useSyncMCPTools();
    const logsQ = useMCPCallLogs();

    // Cache settings
    const [cacheEnabled, setCacheEnabled] = useState(false);
    const [cacheSemantic, setCacheSemantic] = useState(false);
    const [cacheTTL, setCacheTTL] = useState('3600');
    const [cacheMax, setCacheMax] = useState('2000');
    const [cacheRatio, setCacheRatio] = useState('0.2');

    // Observability settings
    const [otelEnabled, setOtelEnabled] = useState(false);
    const [otelEndpoint, setOtelEndpoint] = useState('');
    const [otelHeaders, setOtelHeaders] = useState('');
    const [otelHeadersSet, setOtelHeadersSet] = useState(false);
    const [otelService, setOtelService] = useState('switchyard');
    const [otelSample, setOtelSample] = useState('1.0');
    const [lfEnabled, setLfEnabled] = useState(false);
    const [lfHost, setLfHost] = useState('https://cloud.langfuse.com');
    const [lfPub, setLfPub] = useState('');
    const [lfSec, setLfSec] = useState('');
    const [lfSecSet, setLfSecSet] = useState(false);
    const [sinkEnabled, setSinkEnabled] = useState(false);
    const [sinkType, setSinkType] = useState('clickhouse');
    const [sinkEndpoint, setSinkEndpoint] = useState('');
    const [sinkAuth, setSinkAuth] = useState('');
    const [sinkAuthSet, setSinkAuthSet] = useState(false);
    const [sinkBucket, setSinkBucket] = useState('');

    // MCP create form
    const [mcpName, setMcpName] = useState('');
    const [mcpSlug, setMcpSlug] = useState('');
    const [mcpURL, setMcpURL] = useState('');
    const [mcpSecret, setMcpSecret] = useState('');
    const [mcpPrice, setMcpPrice] = useState('0');

    useEffect(() => {
        if (!settings || initialized.current) return;
        initialized.current = true;
        const get = (k: string) => settings.find((s) => s.key === k)?.value ?? '';
        queueMicrotask(() => {
            setCacheEnabled(get(SettingKey.ResponseCacheEnabled) === 'true');
            setCacheSemantic(get(SettingKey.ResponseCacheSemantic) === 'true');
            setCacheTTL(get(SettingKey.ResponseCacheTTLSeconds) || '3600');
            setCacheMax(get(SettingKey.ResponseCacheMaxEntries) || '2000');
            setCacheRatio(get(SettingKey.ResponseCachePriceRatio) || '0.2');

            setOtelEnabled(get(SettingKey.OTelEnabled) === 'true');
            setOtelEndpoint(get(SettingKey.OTelEndpoint));
            setOtelHeadersSet(get(SettingKey.OTelHeaders) === TOKEN_CONFIGURED);
            setOtelService(get(SettingKey.OTelServiceName) || 'switchyard');
            setOtelSample(get(SettingKey.OTelSampleRatio) || '1.0');
            setLfEnabled(get(SettingKey.LangfuseEnabled) === 'true');
            setLfHost(get(SettingKey.LangfuseHost) || 'https://cloud.langfuse.com');
            setLfPub(get(SettingKey.LangfusePublicKey));
            setLfSecSet(get(SettingKey.LangfuseSecretKey) === TOKEN_CONFIGURED);
            setSinkEnabled(get(SettingKey.LogSinkEnabled) === 'true');
            setSinkType(get(SettingKey.LogSinkType) || 'clickhouse');
            setSinkEndpoint(get(SettingKey.LogSinkEndpoint));
            setSinkAuthSet(get(SettingKey.LogSinkAuth) === TOKEN_CONFIGURED);
            setSinkBucket(get(SettingKey.LogSinkBucket));
        });
    }, [settings]);

    const save = (key: string, value: string, onOk?: () => void) => {
        setSetting.mutate(
            { key, value },
            {
                onSuccess: () => {
                    toast.success(t('saved'));
                    onOk?.();
                },
                onError: (err) => toast.error(err.message),
            },
        );
    };

    const handleCreateMCP = (e: React.FormEvent) => {
        e.preventDefault();
        if (!mcpName.trim() || !mcpURL.trim()) return;
        createMCP.mutate(
            {
                name: mcpName.trim(),
                slug: mcpSlug.trim() || mcpName.trim().toLowerCase().replace(/\s+/g, '-'),
                endpoint_url: mcpURL.trim(),
                auth_type: mcpSecret.trim() ? 'bearer' : 'none',
                auth_secret: mcpSecret.trim() || undefined,
                price_per_call: parseFloat(mcpPrice) || 0,
                enabled: true,
                public: true,
            },
            {
                onSuccess: () => {
                    setMcpName('');
                    setMcpSlug('');
                    setMcpURL('');
                    setMcpSecret('');
                    setMcpPrice('0');
                    toast.success(t('mcp.created'));
                },
                onError: (err) => toast.error(err.message),
            },
        );
    };

    const copyMCPConfig = async (slug: string) => {
        const origin = typeof window !== 'undefined' ? window.location.origin : 'https://your-gateway.example';
        const snippet = JSON.stringify({
            mcpServers: {
                [slug]: {
                    url: `${origin}/mcp/${slug}`,
                    headers: { Authorization: 'Bearer <YOUR_API_KEY>' },
                },
            },
        }, null, 2);
        try {
            await navigator.clipboard.writeText(snippet);
            toast.success(t('mcp.copied'));
        } catch {
            toast.error(t('mcp.copyFailed'));
        }
    };

    const cluster = clusterQ.data;
    const cache = cacheQ.data;
    const obs = obsQ.data;
    const servers = mcpQ.data ?? [];
    const logs = logsQ.data ?? [];

    return (
        <section className="w-full space-y-4 rounded-3xl border border-border bg-card p-6">
            <div className="flex items-center gap-2">
                <Layers className="size-5 text-primary" />
                <div>
                    <h2 className="text-lg font-bold text-card-foreground">{t('title')}</h2>
                    <p className="text-xs text-muted-foreground">{t('description')}</p>
                </div>
            </div>

            <Tabs defaultValue="cache" className="w-full">
                <TabsList className="grid w-full grid-cols-4 rounded-xl">
                    <TabsTrigger value="cache" className="rounded-lg text-xs"><Zap className="mr-1 size-3.5" />{t('tabs.cache')}</TabsTrigger>
                    <TabsTrigger value="obs" className="rounded-lg text-xs"><Activity className="mr-1 size-3.5" />{t('tabs.obs')}</TabsTrigger>
                    <TabsTrigger value="ha" className="rounded-lg text-xs"><Database className="mr-1 size-3.5" />{t('tabs.ha')}</TabsTrigger>
                    <TabsTrigger value="mcp" className="rounded-lg text-xs"><Blocks className="mr-1 size-3.5" />{t('tabs.mcp')}</TabsTrigger>
                </TabsList>

                <TabsContent value="cache" className="space-y-3 pt-3 text-xs">
                    <label className="flex items-center justify-between">
                        <span>{t('cache.enabled')}</span>
                        <Switch checked={cacheEnabled} onCheckedChange={(v) => { setCacheEnabled(v); save(SettingKey.ResponseCacheEnabled, String(v)); }} />
                    </label>
                    <label className="flex items-center justify-between">
                        <span>{t('cache.semantic')}</span>
                        <Switch checked={cacheSemantic} onCheckedChange={(v) => { setCacheSemantic(v); save(SettingKey.ResponseCacheSemantic, String(v)); }} />
                    </label>
                    <div className="grid grid-cols-3 gap-2">
                        <div className="space-y-1">
                            <span className="text-muted-foreground">{t('cache.ttl')}</span>
                            <Input className="h-8 rounded-xl text-xs" value={cacheTTL} onChange={(e) => setCacheTTL(e.target.value)} onBlur={() => save(SettingKey.ResponseCacheTTLSeconds, cacheTTL)} />
                        </div>
                        <div className="space-y-1">
                            <span className="text-muted-foreground">{t('cache.maxEntries')}</span>
                            <Input className="h-8 rounded-xl text-xs" value={cacheMax} onChange={(e) => setCacheMax(e.target.value)} onBlur={() => save(SettingKey.ResponseCacheMaxEntries, cacheMax)} />
                        </div>
                        <div className="space-y-1">
                            <span className="text-muted-foreground">{t('cache.priceRatio')}</span>
                            <Input className="h-8 rounded-xl text-xs" value={cacheRatio} onChange={(e) => setCacheRatio(e.target.value)} onBlur={() => save(SettingKey.ResponseCachePriceRatio, cacheRatio)} />
                        </div>
                    </div>
                    {cache && (
                        <div className="grid grid-cols-2 gap-2 rounded-2xl bg-muted/35 p-3 sm:grid-cols-4">
                            <div><div className="text-muted-foreground">{t('cache.entries')}</div><div className="font-semibold">{cache.entries}</div></div>
                            <div><div className="text-muted-foreground">{t('cache.hitMiss')}</div><div className="font-semibold">{cache.hits} / {cache.misses}</div></div>
                            <div><div className="text-muted-foreground">{t('cache.saved')}</div><div className="font-semibold">${formatAmount(cache.saved_upstream_cost)}</div></div>
                            <div className="flex items-center justify-end">
                                <Button size="sm" variant="outline" className="h-7 rounded-lg text-xs" disabled={clearCache.isPending} onClick={() => clearCache.mutate(undefined, { onSuccess: () => toast.success(t('cache.cleared')) })}>
                                    {t('cache.clear')}
                                </Button>
                            </div>
                        </div>
                    )}
                </TabsContent>

                <TabsContent value="obs" className="space-y-3 pt-3 text-xs">
                    <div className="space-y-2 rounded-xl border border-border/60 p-3">
                        <div className="flex items-center justify-between font-medium">
                            <span>OpenTelemetry (OTLP/HTTP)</span>
                            <div className="flex items-center gap-2">
                                <Button size="sm" variant="ghost" className="h-6 px-2 text-[11px]" onClick={() => testObs.mutate('otel', { onSuccess: () => toast.success(t('obs.testOk')), onError: (e) => toast.error(e.message) })}>
                                    <FlaskConical className="size-3" />{t('obs.test')}
                                </Button>
                                <Switch checked={otelEnabled} onCheckedChange={(v) => { setOtelEnabled(v); save(SettingKey.OTelEnabled, String(v)); }} />
                            </div>
                        </div>
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                            <Input className="h-8 rounded-xl text-xs" placeholder="https://collector/v1/traces" value={otelEndpoint} onChange={(e) => setOtelEndpoint(e.target.value)} onBlur={() => save(SettingKey.OTelEndpoint, otelEndpoint)} />
                            <Input type="password" className="h-8 rounded-xl text-xs" placeholder={otelHeadersSet ? t('secretConfigured') : 'Authorization=Bearer ...'} value={otelHeaders} onChange={(e) => setOtelHeaders(e.target.value)} onBlur={() => { if (otelHeaders.trim()) save(SettingKey.OTelHeaders, otelHeaders, () => { setOtelHeadersSet(true); setOtelHeaders(''); }); }} />
                            <Input className="h-8 rounded-xl text-xs" placeholder="switchyard" value={otelService} onChange={(e) => setOtelService(e.target.value)} onBlur={() => save(SettingKey.OTelServiceName, otelService)} />
                            <Input className="h-8 rounded-xl text-xs" placeholder="1.0" value={otelSample} onChange={(e) => setOtelSample(e.target.value)} onBlur={() => save(SettingKey.OTelSampleRatio, otelSample)} />
                        </div>
                    </div>

                    <div className="space-y-2 rounded-xl border border-border/60 p-3">
                        <div className="flex items-center justify-between font-medium">
                            <span>Langfuse</span>
                            <div className="flex items-center gap-2">
                                <Button size="sm" variant="ghost" className="h-6 px-2 text-[11px]" onClick={() => testObs.mutate('langfuse', { onSuccess: () => toast.success(t('obs.testOk')), onError: (e) => toast.error(e.message) })}>
                                    <FlaskConical className="size-3" />{t('obs.test')}
                                </Button>
                                <Switch checked={lfEnabled} onCheckedChange={(v) => { setLfEnabled(v); save(SettingKey.LangfuseEnabled, String(v)); }} />
                            </div>
                        </div>
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                            <Input className="h-8 rounded-xl text-xs" placeholder="https://cloud.langfuse.com" value={lfHost} onChange={(e) => setLfHost(e.target.value)} onBlur={() => save(SettingKey.LangfuseHost, lfHost)} />
                            <Input className="h-8 rounded-xl text-xs" placeholder="pk-lf-..." value={lfPub} onChange={(e) => setLfPub(e.target.value)} onBlur={() => save(SettingKey.LangfusePublicKey, lfPub)} />
                            <Input type="password" className="h-8 rounded-xl text-xs" placeholder={lfSecSet ? t('secretConfigured') : 'sk-lf-...'} value={lfSec} onChange={(e) => setLfSec(e.target.value)} onBlur={() => { if (lfSec.trim()) save(SettingKey.LangfuseSecretKey, lfSec, () => { setLfSecSet(true); setLfSec(''); }); }} />
                        </div>
                    </div>

                    <div className="space-y-2 rounded-xl border border-border/60 p-3">
                        <div className="flex items-center justify-between font-medium">
                            <span>{t('obs.sinkTitle')}</span>
                            <div className="flex items-center gap-2">
                                <Button size="sm" variant="ghost" className="h-6 px-2 text-[11px]" onClick={() => testObs.mutate('sink', { onSuccess: () => toast.success(t('obs.testOk')), onError: (e) => toast.error(e.message) })}>
                                    <FlaskConical className="size-3" />{t('obs.test')}
                                </Button>
                                <Switch checked={sinkEnabled} onCheckedChange={(v) => { setSinkEnabled(v); save(SettingKey.LogSinkEnabled, String(v)); }} />
                            </div>
                        </div>
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-4">
                            <select className="h-8 rounded-xl border border-input bg-background px-2 text-xs" value={sinkType} onChange={(e) => { setSinkType(e.target.value); save(SettingKey.LogSinkType, e.target.value); }}>
                                <option value="clickhouse">ClickHouse</option>
                                <option value="s3">S3 / R2</option>
                                <option value="webhook">Webhook</option>
                            </select>
                            <Input className="h-8 rounded-xl text-xs" placeholder="Endpoint URL" value={sinkEndpoint} onChange={(e) => setSinkEndpoint(e.target.value)} onBlur={() => save(SettingKey.LogSinkEndpoint, sinkEndpoint)} />
                            <Input className="h-8 rounded-xl text-xs" placeholder="Bucket (optional)" value={sinkBucket} onChange={(e) => setSinkBucket(e.target.value)} onBlur={() => save(SettingKey.LogSinkBucket, sinkBucket)} />
                            <Input type="password" className="h-8 rounded-xl text-xs" placeholder={sinkAuthSet ? t('secretConfigured') : 'Auth'} value={sinkAuth} onChange={(e) => setSinkAuth(e.target.value)} onBlur={() => { if (sinkAuth.trim()) save(SettingKey.LogSinkAuth, sinkAuth, () => { setSinkAuthSet(true); setSinkAuth(''); }); }} />
                        </div>
                    </div>

                    {obs && (
                        <div className="flex flex-wrap gap-3 rounded-xl bg-muted/35 px-3 py-2 text-[11px]">
                            <span>OTel: {obs.otel_sent}/{obs.otel_errors}</span>
                            <span>Langfuse: {obs.langfuse_sent}/{obs.langfuse_errors}</span>
                            <span>Sink: {obs.sink_sent}/{obs.sink_errors}</span>
                            <span>{t('obs.dropped')}: {obs.dropped}</span>
                            <span>{t('obs.queue')}: {obs.queue_depth}</span>
                        </div>
                    )}
                </TabsContent>

                <TabsContent value="ha" className="space-y-3 pt-3 text-xs">
                    {cluster ? (
                        <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
                            <div className="rounded-xl bg-muted/35 p-3"><div className="text-muted-foreground">{t('ha.instance')}</div><div className="truncate font-mono font-semibold">{cluster.instance_id}</div></div>
                            <div className="rounded-xl bg-muted/35 p-3"><div className="text-muted-foreground">{t('ha.dialect')}</div><div className="font-semibold uppercase">{cluster.db_dialect}</div></div>
                            <div className="rounded-xl bg-muted/35 p-3"><div className="text-muted-foreground">{t('ha.role')}</div><Badge variant={cluster.is_leader ? 'default' : 'secondary'}>{cluster.is_leader ? t('ha.leader') : t('ha.follower')}</Badge></div>
                            <div className="rounded-xl bg-muted/35 p-3"><div className="text-muted-foreground">{t('ha.mode')}</div><div className="font-semibold">{cluster.ha_enabled ? t('ha.multiNode') : t('ha.singleNode')}</div></div>
                            <div className="rounded-xl bg-muted/35 p-3"><div className="text-muted-foreground">Redis</div><div className="font-semibold">{cluster.redis_enabled ? (cluster.redis_connected ? t('ha.connected') : t('ha.disconnected')) : t('ha.disabled')}</div></div>
                            <div className="rounded-xl bg-muted/35 p-3"><div className="text-muted-foreground">{t('ha.lease')}</div><div className="font-semibold">{cluster.lease_seconds}s</div></div>
                        </div>
                    ) : (
                        <div className="py-6 text-center text-muted-foreground"><Loader2 className="mx-auto size-4 animate-spin" /></div>
                    )}
                    <p className="text-[11px] text-muted-foreground">{t('ha.hint')}</p>
                </TabsContent>

                <TabsContent value="mcp" className="space-y-3 pt-3 text-xs">
                    <form onSubmit={handleCreateMCP} className="grid grid-cols-1 gap-2 rounded-2xl border border-border/60 bg-muted/20 p-3 sm:grid-cols-5">
                        <Input className="h-8 rounded-xl text-xs" placeholder={t('mcp.name')} value={mcpName} onChange={(e) => setMcpName(e.target.value)} required />
                        <Input className="h-8 rounded-xl text-xs" placeholder="slug" value={mcpSlug} onChange={(e) => setMcpSlug(e.target.value)} />
                        <Input className="h-8 rounded-xl text-xs" placeholder="https://mcp.example/rpc" value={mcpURL} onChange={(e) => setMcpURL(e.target.value)} required />
                        <Input type="password" className="h-8 rounded-xl text-xs" placeholder="Bearer Secret" value={mcpSecret} onChange={(e) => setMcpSecret(e.target.value)} />
                        <div className="flex gap-1.5">
                            <Input type="number" step="0.001" min="0" className="h-8 w-20 rounded-xl text-xs" placeholder="$" value={mcpPrice} onChange={(e) => setMcpPrice(e.target.value)} />
                            <Button type="submit" size="sm" className="h-8 rounded-xl text-xs" disabled={createMCP.isPending}><Plus className="size-3.5" /></Button>
                        </div>
                    </form>

                    <div className="space-y-1.5">
                        {servers.length === 0 ? (
                            <p className="py-3 text-center text-muted-foreground">{t('mcp.empty')}</p>
                        ) : servers.map((s) => (
                            <div key={s.id} className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/60 px-3 py-2">
                                <div className="space-y-0.5">
                                    <div className="flex items-center gap-2 font-medium">
                                        <span>{s.name}</span>
                                        <Badge variant="outline" className="font-mono text-[10px]">/mcp/{s.slug}</Badge>
                                        <Badge variant="secondary" className="text-[10px]">{s.tools?.length ?? 0} tools</Badge>
                                    </div>
                                    <div className="text-[11px] text-muted-foreground">
                                        ${formatAmount(s.price_per_call)}/call · {s.total_calls} calls · ${formatAmount(s.total_revenue)} rev
                                    </div>
                                </div>
                                <div className="flex items-center gap-1">
                                    <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => syncMCP.mutate(s.id, { onSuccess: () => toast.success(t('mcp.synced')), onError: (e) => toast.error(e.message) })}>
                                        <RefreshCw className="size-3" />
                                    </Button>
                                    <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => void copyMCPConfig(s.slug)}>
                                        <Copy className="size-3" />
                                    </Button>
                                    <Button size="sm" variant="ghost" className="h-7 px-2 text-xs text-destructive" onClick={() => deleteMCP.mutate(s.id)}>
                                        <Trash2 className="size-3" />
                                    </Button>
                                </div>
                            </div>
                        ))}
                    </div>

                    {logs.length > 0 && (
                        <div className="max-h-36 overflow-auto rounded-xl border border-border/50">
                            <table className="w-full text-left text-[11px]">
                                <thead className="bg-muted/60 text-muted-foreground">
                                    <tr>
                                        <th className="px-2 py-1">Server</th>
                                        <th className="px-2 py-1">Method / Tool</th>
                                        <th className="px-2 py-1 text-right">Status</th>
                                        <th className="px-2 py-1 text-right">Cost</th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y divide-border/40">
                                    {logs.map((l) => (
                                        <tr key={l.id}>
                                            <td className="px-2 py-1 font-mono">{l.server_slug}</td>
                                            <td className="px-2 py-1">{l.tool_name || l.method}</td>
                                            <td className="px-2 py-1 text-right">{l.status_code}</td>
                                            <td className="px-2 py-1 text-right">${formatAmount(l.cost)}</td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}
                </TabsContent>
            </Tabs>
        </section>
    );
}

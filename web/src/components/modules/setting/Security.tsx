import { useEffect, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { ShieldAlert, Plus, Trash2, Loader2, Upload, FlaskConical } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs';
import { OAuthSettingsTab } from './OAuthSettingsTab';
import { useSettingList, useSetSetting, SettingKey } from '@/api/setting';
import {
    useGuardRules,
    useCreateGuardRule,
    useImportGuardRules,
    useUpdateGuardRule,
    useDeleteGuardRule,
    useTestGuardText,
    type GuardAction,
} from '@/api/guard';

const TOKEN_CONFIGURED = '__configured__';

export function SettingSecurity() {
    const t = useTranslations('setting.security');
    const { data: settings } = useSettingList();
    const setSetting = useSetSetting();
    const { data: rulesData } = useGuardRules();
    const createRule = useCreateGuardRule();
    const importRules = useImportGuardRules();
    const updateRule = useUpdateGuardRule();
    const deleteRule = useDeleteGuardRule();
    const testGuard = useTestGuardText();

    const initialized = useRef(false);
    const [guardEnabled, setGuardEnabled] = useState(false);
    const [guardCheckOutput, setGuardCheckOutput] = useState(false);
    const [guardDefaultAction, setGuardDefaultAction] = useState<'block' | 'audit'>('block');
    const [guardExemptAdmin, setGuardExemptAdmin] = useState(true);
    const [guardExtProvider, setGuardExtProvider] = useState('');
    const [guardExtURL, setGuardExtURL] = useState('');
    const [guardExtKey, setGuardExtKey] = useState('');
    const [guardExtKeyConfigured, setGuardExtKeyConfigured] = useState(false);
    const [guardExtModel, setGuardExtModel] = useState('omni-moderation-latest');

    const [turnstileEnabled, setTurnstileEnabled] = useState(false);
    const [turnstileSiteKey, setTurnstileSiteKey] = useState('');
    const [turnstileSecret, setTurnstileSecret] = useState('');
    const [turnstileSecretConfigured, setTurnstileSecretConfigured] = useState(false);
    const [emailAllowDomains, setEmailAllowDomains] = useState('');
    const [emailBlockDomains, setEmailBlockDomains] = useState('');
    const [ipHourlyLimit, setIpHourlyLimit] = useState('5');
    const [ipDailyLimit, setIpDailyLimit] = useState('10');
    const [referralBlockSameIP, setReferralBlockSameIP] = useState(true);

    const [anomalyEnabled, setAnomalyEnabled] = useState(true);
    const [anomalyMultiplier, setAnomalyMultiplier] = useState('5');
    const [anomalyThreshold, setAnomalyThreshold] = useState('20');
    const [anomalyAutoFreeze, setAnomalyAutoFreeze] = useState(false);
    const [usageEstimateFallback, setUsageEstimateFallback] = useState(true);

    // Guard rule form
    const [newWord, setNewWord] = useState('');
    const [newCategory, setNewCategory] = useState('custom');
    const [newAction, setNewAction] = useState<GuardAction>('block');
    const [batchWords, setBatchWords] = useState('');
    const [showImport, setShowImport] = useState(false);
    const [testInput, setTestInput] = useState('');

    useEffect(() => {
        if (!settings || initialized.current) return;
        initialized.current = true;
        const get = (k: string) => settings.find((s) => s.key === k)?.value ?? '';
        queueMicrotask(() => {
            setGuardEnabled(get(SettingKey.GuardEnabled) === 'true');
            setGuardCheckOutput(get(SettingKey.GuardCheckOutput) === 'true');
            setGuardDefaultAction(get(SettingKey.GuardDefaultAction) === 'audit' ? 'audit' : 'block');
            setGuardExemptAdmin(get(SettingKey.GuardExemptAdmin) !== 'false');
            setGuardExtProvider(get(SettingKey.GuardExternalProvider));
            setGuardExtURL(get(SettingKey.GuardExternalURL));
            setGuardExtKeyConfigured(get(SettingKey.GuardExternalAPIKey) === TOKEN_CONFIGURED);
            setGuardExtModel(get(SettingKey.GuardExternalModel) || 'omni-moderation-latest');

            setTurnstileEnabled(get(SettingKey.TurnstileEnabled) === 'true');
            setTurnstileSiteKey(get(SettingKey.TurnstileSiteKey));
            setTurnstileSecretConfigured(get(SettingKey.TurnstileSecretKey) === TOKEN_CONFIGURED);
            setEmailAllowDomains(get(SettingKey.RegisterEmailAllowDomains));
            setEmailBlockDomains(get(SettingKey.RegisterEmailBlockDomains));
            setIpHourlyLimit(get(SettingKey.RegisterIPHourlyLimit) || '5');
            setIpDailyLimit(get(SettingKey.RegisterIPDailyLimit) || '10');
            setReferralBlockSameIP(get(SettingKey.ReferralBlockSameIP) !== 'false');

            setAnomalyEnabled(get(SettingKey.AnomalyDetectEnabled) !== 'false');
            setAnomalyMultiplier(get(SettingKey.AnomalySpikeMultiplier) || '5');
            setAnomalyThreshold(get(SettingKey.AnomalyHourlyThreshold) || '20');
            setAnomalyAutoFreeze(get(SettingKey.AnomalyAutoFreezeKey) === 'true');
            setUsageEstimateFallback(get(SettingKey.UsageEstimateFallback) !== 'false');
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
                onError: (err) => toast.error(err instanceof Error ? err.message : t('saveFailed')),
            },
        );
    };

    const rules = rulesData?.items ?? [];

    return (
        <section className="rounded-3xl border border-border bg-card p-5 space-y-4">
            <div className="flex items-center gap-2">
                <ShieldAlert className="size-5 text-primary" />
                <div>
                    <h2 className="text-base font-semibold text-card-foreground">{t('title')}</h2>
                    <p className="text-xs text-muted-foreground">{t('desc')}</p>
                </div>
            </div>

            <Tabs defaultValue="guard" className="w-full">
                <TabsList className="grid w-full grid-cols-3 rounded-xl">
                    <TabsTrigger value="guard" className="rounded-lg text-xs">{t('tabs.guard')}</TabsTrigger>
                    <TabsTrigger value="antispam" className="rounded-lg text-xs">{t('tabs.antispam')}</TabsTrigger>
                    <TabsTrigger value="anomaly" className="rounded-lg text-xs">{t('tabs.anomaly')}</TabsTrigger>
                    <TabsTrigger value="oauth" className="rounded-lg text-xs">{t('tabs.oauth')}</TabsTrigger>
                </TabsList>

                <TabsContent value="guard" className="space-y-4 pt-3">
                    <div className="grid gap-3">
                        <label className="flex items-center justify-between text-sm">
                            <span>{t('guard.enabled')}</span>
                            <Switch checked={guardEnabled} onCheckedChange={(v) => { setGuardEnabled(v); save(SettingKey.GuardEnabled, String(v)); }} />
                        </label>
                        <label className="flex items-center justify-between text-sm">
                            <span>{t('guard.checkOutput')}</span>
                            <Switch checked={guardCheckOutput} onCheckedChange={(v) => { setGuardCheckOutput(v); save(SettingKey.GuardCheckOutput, String(v)); }} />
                        </label>
                        <label className="flex items-center justify-between text-sm">
                            <span>{t('guard.exemptAdmin')}</span>
                            <Switch checked={guardExemptAdmin} onCheckedChange={(v) => { setGuardExemptAdmin(v); save(SettingKey.GuardExemptAdmin, String(v)); }} />
                        </label>
                        <div className="flex items-center justify-between gap-3">
                            <span className="text-sm">{t('guard.defaultAction')}</span>
                            <Select value={guardDefaultAction} onValueChange={(v) => {
                                const next = v === 'audit' ? 'audit' : 'block';
                                setGuardDefaultAction(next);
                                save(SettingKey.GuardDefaultAction, next);
                            }}>
                                <SelectTrigger className="h-9 w-36 rounded-xl"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="block">{t('guard.actions.block')}</SelectItem>
                                    <SelectItem value="audit">{t('guard.actions.audit')}</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>
                    </div>

                    <div className="rounded-2xl border border-border/60 bg-muted/30 p-3 space-y-2.5">
                        <div className="text-xs font-medium text-foreground">{t('guard.externalTitle')}</div>
                        <div className="grid gap-2 sm:grid-cols-2">
                            <Select value={guardExtProvider || 'none'} onValueChange={(v) => {
                                const next = v === 'none' ? '' : v;
                                setGuardExtProvider(next);
                                save(SettingKey.GuardExternalProvider, next);
                            }}>
                                <SelectTrigger className="h-9 rounded-xl"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="none">{t('guard.externalNone')}</SelectItem>
                                    <SelectItem value="openai">OpenAI / Compatible</SelectItem>
                                </SelectContent>
                            </Select>
                            <Input className="h-9 rounded-xl text-xs" placeholder="omni-moderation-latest" value={guardExtModel}
                                onChange={(e) => setGuardExtModel(e.target.value)}
                                onBlur={() => save(SettingKey.GuardExternalModel, guardExtModel)} />
                            <Input className="h-9 rounded-xl text-xs sm:col-span-2" placeholder={t('guard.externalURLPlaceholder')} value={guardExtURL}
                                onChange={(e) => setGuardExtURL(e.target.value)}
                                onBlur={() => save(SettingKey.GuardExternalURL, guardExtURL)} />
                            <Input className="h-9 rounded-xl text-xs sm:col-span-2" type="password"
                                placeholder={guardExtKeyConfigured ? t('secretConfigured') : t('guard.externalKeyPlaceholder')}
                                value={guardExtKey}
                                onChange={(e) => setGuardExtKey(e.target.value)}
                                onBlur={() => {
                                    if (guardExtKey.trim()) {
                                        save(SettingKey.GuardExternalAPIKey, guardExtKey.trim(), () => {
                                            setGuardExtKey('');
                                            setGuardExtKeyConfigured(true);
                                        });
                                    }
                                }} />
                        </div>
                    </div>

                    <div className="space-y-2">
                        <div className="flex items-center justify-between">
                            <span className="text-xs font-medium text-muted-foreground">{t('guard.rulesTitle', { count: rules.length })}</span>
                            <Button size="sm" variant="outline" className="h-7 rounded-lg text-xs gap-1" onClick={() => setShowImport((v) => !v)}>
                                <Upload className="size-3" />
                                {t('guard.batchImport')}
                            </Button>
                        </div>

                        {showImport && (
                            <div className="rounded-xl border border-border p-3 space-y-2">
                                <textarea
                                    className="w-full min-h-20 rounded-lg border border-input bg-background px-3 py-2 text-xs"
                                    placeholder={t('guard.batchPlaceholder')}
                                    value={batchWords}
                                    onChange={(e) => setBatchWords(e.target.value)}
                                />
                                <Button size="sm" className="h-8 rounded-lg text-xs" disabled={importRules.isPending || !batchWords.trim()} onClick={() => {
                                    importRules.mutate({ words: batchWords, category: newCategory, action: newAction }, {
                                        onSuccess: (res) => {
                                            toast.success(t('guard.importDone', { created: res.created, skipped: res.skipped }));
                                            setBatchWords('');
                                            setShowImport(false);
                                        },
                                        onError: (err) => toast.error(err.message),
                                    });
                                }}>
                                    {importRules.isPending ? <Loader2 className="size-3 animate-spin" /> : t('guard.importSubmit')}
                                </Button>
                            </div>
                        )}

                        <div className="flex flex-wrap gap-2">
                            <Input className="h-9 flex-1 min-w-32 rounded-xl text-xs" placeholder={t('guard.wordPlaceholder')} value={newWord} onChange={(e) => setNewWord(e.target.value)} />
                            <Input className="h-9 w-24 rounded-xl text-xs" placeholder={t('guard.categoryPlaceholder')} value={newCategory} onChange={(e) => setNewCategory(e.target.value)} />
                            <Select value={newAction} onValueChange={(v) => setNewAction(v as GuardAction)}>
                                <SelectTrigger className="h-9 w-24 rounded-xl text-xs"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="block">{t('guard.actions.block')}</SelectItem>
                                    <SelectItem value="redact">{t('guard.actions.redact')}</SelectItem>
                                    <SelectItem value="audit">{t('guard.actions.audit')}</SelectItem>
                                </SelectContent>
                            </Select>
                            <Button size="sm" className="h-9 rounded-xl" disabled={createRule.isPending || !newWord.trim()} onClick={() => {
                                createRule.mutate({ word: newWord, category: newCategory, action: newAction, enabled: true }, {
                                    onSuccess: () => { setNewWord(''); toast.success(t('saved')); },
                                    onError: (err) => toast.error(err.message),
                                });
                            }}>
                                <Plus className="size-4" />
                            </Button>
                        </div>

                        <div className="max-h-48 overflow-y-auto space-y-1.5">
                            {rules.length === 0 ? (
                                <div className="py-3 text-center text-xs text-muted-foreground">{t('guard.emptyRules')}</div>
                            ) : rules.map((r) => (
                                <div key={r.id} className="flex items-center justify-between gap-2 rounded-xl bg-muted/40 px-3 py-1.5 text-xs">
                                    <div className="flex items-center gap-2 min-w-0">
                                        <span className="font-medium truncate">{r.word}</span>
                                        <Badge variant="outline" className="text-[10px]">{r.category}</Badge>
                                        <Badge variant={r.action === 'block' ? 'destructive' : 'secondary'} className="text-[10px]">
                                            {t(`guard.actions.${r.action}`)}
                                        </Badge>
                                    </div>
                                    <div className="flex items-center gap-2 shrink-0">
                                        <Switch checked={r.enabled} onCheckedChange={(v) => updateRule.mutate({ id: r.id, word: r.word, category: r.category, action: r.action, enabled: v })} />
                                        <button type="button" className="text-destructive hover:opacity-80" onClick={() => deleteRule.mutate(r.id)}>
                                            <Trash2 className="size-3.5" />
                                        </button>
                                    </div>
                                </div>
                            ))}
                        </div>

                        <div className="flex gap-2 pt-2 border-t border-border/50">
                            <Input className="h-9 flex-1 rounded-xl text-xs" placeholder={t('guard.testPlaceholder')} value={testInput} onChange={(e) => setTestInput(e.target.value)} />
                            <Button size="sm" variant="outline" className="h-9 rounded-xl gap-1" disabled={testGuard.isPending || !testInput.trim()} onClick={() => {
                                testGuard.mutate(testInput, {
                                    onSuccess: (res) => {
                                        if (res.flagged) {
                                            toast.warning(t('guard.testHit', { action: res.local.action || 'external' }));
                                        } else {
                                            toast.success(t('guard.testClean'));
                                        }
                                    },
                                    onError: (err) => toast.error(err.message),
                                });
                            }}>
                                <FlaskConical className="size-3.5" />
                                {t('guard.testBtn')}
                            </Button>
                        </div>
                    </div>
                </TabsContent>

                <TabsContent value="antispam" className="space-y-3 pt-3">
                    <label className="flex items-center justify-between text-sm">
                        <span>{t('antispam.turnstileEnabled')}</span>
                        <Switch checked={turnstileEnabled} onCheckedChange={(v) => { setTurnstileEnabled(v); save(SettingKey.TurnstileEnabled, String(v)); }} />
                    </label>
                    <Input className="h-9 rounded-xl text-xs" placeholder={t('antispam.siteKeyPlaceholder')} value={turnstileSiteKey}
                        onChange={(e) => setTurnstileSiteKey(e.target.value)}
                        onBlur={() => save(SettingKey.TurnstileSiteKey, turnstileSiteKey.trim())} />
                    <Input className="h-9 rounded-xl text-xs" type="password"
                        placeholder={turnstileSecretConfigured ? t('secretConfigured') : t('antispam.secretKeyPlaceholder')}
                        value={turnstileSecret}
                        onChange={(e) => setTurnstileSecret(e.target.value)}
                        onBlur={() => {
                            if (turnstileSecret.trim()) {
                                save(SettingKey.TurnstileSecretKey, turnstileSecret.trim(), () => {
                                    setTurnstileSecret('');
                                    setTurnstileSecretConfigured(true);
                                });
                            }
                        }} />
                    <div className="space-y-1">
                        <label className="text-xs text-muted-foreground">{t('antispam.emailAllow')}</label>
                        <Input className="h-9 rounded-xl text-xs" placeholder="corp.com, example.edu" value={emailAllowDomains}
                            onChange={(e) => setEmailAllowDomains(e.target.value)}
                            onBlur={() => save(SettingKey.RegisterEmailAllowDomains, emailAllowDomains)} />
                    </div>
                    <div className="space-y-1">
                        <label className="text-xs text-muted-foreground">{t('antispam.emailBlock')}</label>
                        <Input className="h-9 rounded-xl text-xs" placeholder="tempmail.com, mailinator.com" value={emailBlockDomains}
                            onChange={(e) => setEmailBlockDomains(e.target.value)}
                            onBlur={() => save(SettingKey.RegisterEmailBlockDomains, emailBlockDomains)} />
                    </div>
                    <div className="grid grid-cols-2 gap-2">
                        <div className="space-y-1">
                            <label className="text-xs text-muted-foreground">{t('antispam.ipHourly')}</label>
                            <Input className="h-9 rounded-xl text-xs" inputMode="numeric" value={ipHourlyLimit}
                                onChange={(e) => setIpHourlyLimit(e.target.value)}
                                onBlur={() => save(SettingKey.RegisterIPHourlyLimit, ipHourlyLimit)} />
                        </div>
                        <div className="space-y-1">
                            <label className="text-xs text-muted-foreground">{t('antispam.ipDaily')}</label>
                            <Input className="h-9 rounded-xl text-xs" inputMode="numeric" value={ipDailyLimit}
                                onChange={(e) => setIpDailyLimit(e.target.value)}
                                onBlur={() => save(SettingKey.RegisterIPDailyLimit, ipDailyLimit)} />
                        </div>
                    </div>
                    <label className="flex items-center justify-between text-sm pt-1">
                        <span>{t('antispam.referralBlockSameIP')}</span>
                        <Switch checked={referralBlockSameIP} onCheckedChange={(v) => { setReferralBlockSameIP(v); save(SettingKey.ReferralBlockSameIP, String(v)); }} />
                    </label>
                </TabsContent>

                <TabsContent value="anomaly" className="space-y-3 pt-3">
                    <label className="flex items-center justify-between text-sm">
                        <span>{t('anomaly.enabled')}</span>
                        <Switch checked={anomalyEnabled} onCheckedChange={(v) => { setAnomalyEnabled(v); save(SettingKey.AnomalyDetectEnabled, String(v)); }} />
                    </label>
                    <div className="grid grid-cols-2 gap-2">
                        <div className="space-y-1">
                            <label className="text-xs text-muted-foreground">{t('anomaly.multiplier')}</label>
                            <Input className="h-9 rounded-xl text-xs" inputMode="decimal" value={anomalyMultiplier}
                                onChange={(e) => setAnomalyMultiplier(e.target.value)}
                                onBlur={() => save(SettingKey.AnomalySpikeMultiplier, anomalyMultiplier)} />
                        </div>
                        <div className="space-y-1">
                            <label className="text-xs text-muted-foreground">{t('anomaly.hourlyThreshold')}</label>
                            <Input className="h-9 rounded-xl text-xs" inputMode="decimal" value={anomalyThreshold}
                                onChange={(e) => setAnomalyThreshold(e.target.value)}
                                onBlur={() => save(SettingKey.AnomalyHourlyThreshold, anomalyThreshold)} />
                        </div>
                    </div>
                    <label className="flex items-center justify-between text-sm">
                        <span>{t('anomaly.autoFreeze')}</span>
                        <Switch checked={anomalyAutoFreeze} onCheckedChange={(v) => { setAnomalyAutoFreeze(v); save(SettingKey.AnomalyAutoFreezeKey, String(v)); }} />
                    </label>
                    <div className="border-t border-border/60 pt-3">
                        <label className="flex items-center justify-between text-sm">
                            <span>{t('anomaly.usageEstimate')}</span>
                            <Switch checked={usageEstimateFallback} onCheckedChange={(v) => { setUsageEstimateFallback(v); save(SettingKey.UsageEstimateFallback, String(v)); }} />
                        </label>
                        <p className="mt-1 text-xs text-muted-foreground">{t('anomaly.usageEstimateHint')}</p>
                    </div>
                </TabsContent>

                <TabsContent value="oauth">
                    <OAuthSettingsTab />
                </TabsContent>
            </Tabs>
        </section>
    );
}

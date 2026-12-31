import { useId, useMemo, useState } from 'react';
import { useTranslations } from 'use-intl';
import { KeyRound, Plus, Loader, Trash2, Check, X, Info, CalendarDays, Pencil, Maximize2, Download, ChartColumn, Terminal, RefreshCw } from 'lucide-react';
import { motion, AnimatePresence } from 'motion/react';
import { Input } from '@/components/ui/input';
import { Calendar } from '@/components/ui/calendar';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import {
    MorphingDialog,
    MorphingDialogContainer,
    MorphingDialogContent,
    MorphingDialogTrigger,
    useMorphingDialog,
} from '@/components/ui/morphing-dialog';
import {
    useAPIKeyList,
    useCreateAPIKey,
    useUpdateAPIKey,
    useDeleteAPIKey,
    useRotateAPIKey,
    useAPIKeyUsage,
    apiKeyUsageTokens,
    type APIKey,
    type APIKeyUsageTotals,
    type APIKeyUsageReport,
} from '@/api/apikey';
import { useGroupList } from '@/api/group';
import { useOrgList } from '@/api/org';
import { useChannelGroups } from '@/api/channel-group';
import { useAuth } from '@/api/user';
import { toggleGroupID } from '@/components/modules/channel/groupFilter';
import { maskAPIKey, toAPIKeyCreatePayload, toAPIKeyUpdatePayload, type APIKeyFormState } from '@/lib/apikey';
import { useStatsAPIKey } from '@/api/stats';
import { cn } from '@/lib/utils';
import { toast } from 'sonner';
import { CopyIconButton } from '@/components/common/CopyButton';
import { billingExportUrl } from '@/api/billing';
import { downloadFile, isStepUpRequired } from '@/api/client';
import { formatPlainMoney } from '@/lib/money';
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, XAxis, YAxis } from 'recharts';
import { buildUsageChartData, hasUsageSamples, usageDaysSince } from './apiKeyUsageChart';
import { APIKeyQuickstart } from './APIKeyQuickstart';

function toExpireAt(date: Date, time: string): number {
    const t = /^\d{2}:\d{2}$/.test(time) ? time : '00:00';
    const [hh, mm] = t.split(':').map(Number);
    const d = new Date(Date.UTC(date.getFullYear(), date.getMonth(), date.getDate(), hh, mm, 0));
    // 返回 Unix 时间戳（秒）
    return Math.floor(d.getTime() / 1000);
}

function parseExpireDate(expireAt?: number): Date | undefined {
    if (!expireAt) return undefined;
    // 从 Unix 时间戳（秒）转换为 Date
    const d = new Date(expireAt * 1000);
    return isNaN(d.getTime()) ? undefined : d;
}

function normalizeHHmm(input: string): string {
    const cleaned = input.replace(/[^\d:]/g, '');
    const parts = cleaned.includes(':') ? cleaned.split(':') : [cleaned.slice(0, 2), cleaned.slice(2, 4)];
    const hh = Math.min(23, Math.max(0, parseInt(parts[0] || '0', 10)));
    const mm = Math.min(59, Math.max(0, parseInt(parts[1] || '0', 10)));
    return `${hh.toString().padStart(2, '0')}:${mm.toString().padStart(2, '0')}`;
}

function normalizeMoneyInput(input: string): string {
    const cleaned = input.replace(/[^\d.]/g, '');
    const [intPart, ...rest] = cleaned.split('.');
    return rest.length > 0 ? `${intPart}.${rest.join('').slice(0, 6)}` : intPart;
}

// 表单只承载可编辑字段: 明文由服务端生成并只返回一次, 旧 Key 不可替换。
type APIKeyFormData = APIKeyFormState;

interface APIKeyFormProps {
    apiKey?: APIKey;
    isPending: boolean;
    submitLabel: string;
    onSubmit: (data: APIKeyFormData) => void;
    onClose: () => void;
}

function APIKeyForm({ apiKey, isPending, submitLabel, onSubmit, onClose }: APIKeyFormProps) {
    const t = useTranslations('setting');
    const { data: groups = [] } = useGroupList();
    const { data: orgs = [] } = useOrgList();
    const { role } = useAuth();
    const canManageChannelGroups = role === 'admin' || role === 'reseller';
    const { data: channelGroups = [] } = useChannelGroups(canManageChannelGroups);

    const [form, setForm] = useState<APIKeyFormData>(() => ({
        name: apiKey?.name ?? '',
        enabled: apiKey?.enabled ?? true,
        expire_at: apiKey?.expire_at,
        max_cost: apiKey?.max_cost,
        supported_models: apiKey?.supported_models ?? [],
        routing_preference: apiKey?.routing_preference ?? 'inherit',
        // 配额不在本表单编辑, 但更新接口按整行覆盖: 不回传就会把已有配额清零, 故原样带上。
        quota_requests: apiKey?.quota_requests ?? 0,
        quota_input_tokens: apiKey?.quota_input_tokens ?? 0,
        quota_output_tokens: apiKey?.quota_output_tokens ?? 0,
        quota_reset_hour: apiKey?.quota_reset_hour ?? 0,
        allowed_ips: apiKey?.allowed_ips ?? [],
        allowed_channel_group_ids: apiKey?.allowed_channel_group_ids ?? [],
        excluded_channel_group_ids: apiKey?.excluded_channel_group_ids ?? [],
        model_mapping: apiKey?.model_mapping ?? {},
        rpm: apiKey?.rpm ?? 0,
        tpm: apiKey?.tpm ?? 0,
        concurrent: apiKey?.concurrent ?? 0,
        org_id: apiKey?.org_id ?? 0,
        is_management: apiKey?.is_management ?? false,
    }));
    const [allowedIPsInput, setAllowedIPsInput] = useState(() => (apiKey?.allowed_ips ?? []).join(', '));
    const [modelMappingInput, setModelMappingInput] = useState(() =>
        Object.entries(apiKey?.model_mapping ?? {}).map(([k, v]) => `${k}=${v}`).join('\n')
    );
    const [showAdvanced, setShowAdvanced] = useState(() => Boolean(
        (apiKey?.allowed_ips?.length ?? 0) > 0
        || (apiKey?.allowed_channel_group_ids?.length ?? 0) > 0
        || (apiKey?.excluded_channel_group_ids?.length ?? 0) > 0
        || Object.keys(apiKey?.model_mapping ?? {}).length > 0
        || (apiKey?.rpm ?? 0) > 0
        || (apiKey?.tpm ?? 0) > 0
        || (apiKey?.concurrent ?? 0) > 0
    ));
    const [maxCostInput, setMaxCostInput] = useState(() =>
        apiKey?.max_cost != null ? String(apiKey.max_cost) : ''
    );
    const [expireTime, setExpireTime] = useState(() => {
        if (apiKey?.expire_at) {
            const d = new Date(apiKey.expire_at * 1000);
            if (!isNaN(d.getTime())) {
                return `${d.getUTCHours().toString().padStart(2, '0')}:${d.getUTCMinutes().toString().padStart(2, '0')}`;
            }
        }
        return '00:00';
    });
    const [expireOpen, setExpireOpen] = useState(false);

    const availableModels = Array.from(new Set(groups.map((g) => g.name).filter(Boolean)));
    const selectedModels = form.supported_models ?? [];
    const supportedModels = new Set(selectedModels);

    const expireDate = parseExpireDate(form.expire_at);
    const neverExpire = !form.expire_at;
    const isUnlimitedCost = maxCostInput.trim() === '';

    const expireLabel = neverExpire
        ? t('apiKey.form.neverExpire')
        : expireDate
            ? expireDate.toLocaleDateString()
            : t('apiKey.form.selectDate');

    const updateForm = (updater: Partial<APIKeyFormData>) => {
        setForm((prev) => ({ ...prev, ...updater }));
    };

    const handleSelectDate = (d: Date | undefined) => {
        if (d) {
            updateForm({ expire_at: toExpireAt(d, expireTime) });
            setExpireOpen(false);
        } else {
            updateForm({ expire_at: undefined });
        }
    };

    const handleTimeBlur = () => {
        if (!expireDate) return;
        const normalized = normalizeHHmm(expireTime);
        setExpireTime(normalized);
        updateForm({ expire_at: toExpireAt(expireDate, normalized) });
    };

    const handleToggleNeverExpire = () => {
        if (neverExpire) {
            updateForm({ expire_at: toExpireAt(new Date(), expireTime) });
        } else {
            updateForm({ expire_at: undefined });
            setExpireOpen(false);
        }
    };

    const handleMaxCostChange = (val: string) => {
        const normalized = normalizeMoneyInput(val);
        setMaxCostInput(normalized);
        const num = parseFloat(normalized);
        updateForm({ max_cost: Number.isFinite(num) ? num : undefined });
    };

    const handleClearMaxCost = () => {
        setMaxCostInput('');
        updateForm({ max_cost: undefined });
    };

    const handleSubmit = (e: React.FormEvent) => {
        e.preventDefault();
        if (!form.name.trim()) return;
        onSubmit(form);
    };

    return (
        <form onSubmit={handleSubmit} className="grid gap-2">
            <label className="grid gap-1 text-xs text-muted-foreground">
                {t('apiKey.form.name')}
                <Input
                    type="text"
                    value={form.name}
                    onChange={(e) => updateForm({ name: e.target.value })}
                    className="h-9 text-sm rounded-xl"
                    disabled={isPending}
                    required
                />
            </label>

            {/*密钥值不可填也不可改: 服务端生成, 创建后只展示一次; 旧 Key 不可替换。 */}
            {apiKey ? (
                <div className="grid gap-1 text-xs text-muted-foreground">
                    {t('apiKey.form.currentKey')}
                    <code className="truncate rounded-xl border border-border/50 bg-muted/40 px-3 py-2 font-mono text-xs text-muted-foreground">
                        {maskAPIKey(apiKey.key_prefix, apiKey.key_last4)}
                    </code>
                </div>
            ) : (
                <div className="space-y-2">
                    <div className="rounded-xl border border-border/50 bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
                        {t('apiKey.form.valueHint')}
                    </div>
                    {orgs.length > 0 && (
                        <label className="grid gap-1 text-xs text-muted-foreground">
                            {t('apiKey.form.organization')}
                            <select
                                className="h-9 rounded-xl border border-input bg-background px-3 text-sm text-foreground"
                                value={form.org_id ?? 0}
                                onChange={(e) => updateForm({ org_id: Number(e.target.value) })}
                                disabled={isPending}
                            >
                                <option value={0}>{t('apiKey.form.personalAccount')}</option>
                                {orgs.map((o) => (
                                    <option key={o.id} value={o.id}>{o.name}</option>
                                ))}
                            </select>
                        </label>
                    )}
                    <label className="flex items-center justify-between gap-2 rounded-xl border border-border/60 bg-muted/20 px-3 py-2 text-xs">
                        <div>
                            <div className="font-medium text-foreground">{t('apiKey.form.managementKey')}</div>
                            <div className="text-[11px] text-muted-foreground">{t('apiKey.form.managementKeyHint')}</div>
                        </div>
                        <Switch
                            checked={Boolean(form.is_management)}
                            onCheckedChange={(checked) => updateForm({ is_management: checked })}
                            disabled={isPending}
                        />
                    </label>
                </div>
            )}

            <div className="grid gap-1 text-xs text-muted-foreground">
                {t('apiKey.form.maxCost')}
                <div className="flex items-center gap-2">
                    <div className="relative flex-1">
                        <span className="absolute left-3 top-1/2 -translate-y-1/2 text-sm text-muted-foreground">$</span>
                        <Input
                            type="text"
                            inputMode="decimal"
                            placeholder={t('apiKey.form.maxCostPlaceholder')}
                            value={maxCostInput}
                            onChange={(e) => handleMaxCostChange(e.target.value)}
                            className="h-9 text-sm rounded-xl pl-7"
                            disabled={isPending}
                        />
                    </div>
                    <button
                        type="button"
                        onClick={handleClearMaxCost}
                        disabled={isPending}
                        aria-pressed={isUnlimitedCost}
                        className={cn(
                            'h-9 px-3 rounded-xl border text-sm transition-colors shrink-0',
                            isUnlimitedCost
                                ? 'bg-primary text-primary-foreground border-primary/30'
                                : 'border-border bg-muted/20 text-foreground hover:bg-muted/30',
                            isPending && 'opacity-50 cursor-not-allowed'
                        )}
                    >
                        {t('apiKey.form.unlimited')}
                    </button>
                </div>
            </div>

            <div className="grid gap-1 text-xs text-muted-foreground">
                {t('apiKey.form.expireAt')}
                <div className="flex items-center gap-2 relative">
                    <Popover
                        open={expireOpen && !neverExpire}
                        onOpenChange={setExpireOpen}
                    >
                        <PopoverTrigger asChild>
                            <button
                                type="button"
                                disabled={isPending || neverExpire}
                                className="h-9 flex-1 flex items-center justify-between gap-2 rounded-xl border border-border bg-muted/20 px-3 text-sm text-foreground transition-colors hover:bg-muted/30 disabled:opacity-50"
                            >
                                <span className="truncate">{expireLabel}</span>
                                <CalendarDays className="size-4 text-muted-foreground" />
                            </button>
                        </PopoverTrigger>
                        <PopoverContent
                            align="start"
                            side="bottom"
                            sideOffset={8}
                            className="w-fit rounded-2xl border border-border/60 shadow-xl overflow-hidden bg-card p-0"
                        >
                            <Calendar
                                mode="single"
                                selected={expireDate}
                                onSelect={handleSelectDate}
                                disabled={isPending}
                                classNames={{ today: '' }}
                            />
                        </PopoverContent>
                    </Popover>

                    <Input
                        type="text"
                        value={expireTime}
                        onChange={(e) => setExpireTime(e.target.value.replace(/[^\d:]/g, '').slice(0, 5))}
                        onBlur={handleTimeBlur}
                        className="h-9 w-[92px] text-sm rounded-xl"
                        disabled={isPending || neverExpire || !expireDate}
                        inputMode="numeric"
                        placeholder="HH:mm"
                    />

                    <button
                        type="button"
                        onClick={handleToggleNeverExpire}
                        disabled={isPending}
                        aria-pressed={neverExpire}
                        className={cn(
                            'h-9 px-3 rounded-xl border text-sm transition-colors whitespace-nowrap shrink-0',
                            neverExpire
                                ? 'bg-primary text-primary-foreground border-primary/30'
                                : 'border-border bg-muted/20 text-foreground hover:bg-muted/30',
                            isPending && 'opacity-50 cursor-not-allowed'
                        )}
                    >
                        {t('apiKey.form.neverExpire')}
                    </button>
                </div>
            </div>

            <div className="grid gap-1">
                <div className="text-xs text-muted-foreground">{t('apiKey.form.supportedModels')}</div>
                <div className="max-h-40 overflow-auto rounded-xl p-2">
                    {availableModels.length === 0 ? (
                        <div className="text-xs text-muted-foreground py-2 text-center">
                            {t('apiKey.form.noModels')}
                        </div>
                    ) : (
                        <div className="flex flex-wrap gap-2">
                            {availableModels.map((m) => {
                                const checked = supportedModels.has(m);
                                return (
                                    <button
                                        key={m}
                                        type="button"
                                        disabled={isPending}
                                        onClick={() => updateForm({
                                            supported_models: checked
                                                ? selectedModels.filter((name) => name !== m)
                                                : [...selectedModels, m],
                                        })}
                                        className="text-left disabled:opacity-50"
                                    >
                                        <Badge
                                            variant={checked ? 'default' : 'outline'}
                                            className={cn(
                                                'cursor-pointer select-none',
                                                !checked && 'bg-background/40 hover:bg-background/70'
                                            )}
                                        >
                                            {m}
                                        </Badge>
                                    </button>
                                );
                            })}
                        </div>
                    )}
                </div>
                <div className="text-[11px] text-muted-foreground/80">{t('apiKey.form.modelsHint')}</div>
            </div>

            <div className="grid gap-1">
                <label htmlFor="apikey-routing-preference" className="text-xs text-muted-foreground">
                    {t('apiKey.form.routingPreference')}
                </label>
                <Select
                    value={form.routing_preference ?? 'inherit'}
                    onValueChange={(value) =>
                        updateForm({ routing_preference: value as APIKeyFormData['routing_preference'] })
                    }
                    disabled={isPending}
                >
                    <SelectTrigger id="apikey-routing-preference" className="w-full rounded-xl">
                        <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="inherit">{t('apiKey.form.routingOptions.inherit')}</SelectItem>
                        <SelectItem value="balanced">{t('apiKey.form.routingOptions.balanced')}</SelectItem>
                        <SelectItem value="price">{t('apiKey.form.routingOptions.price')}</SelectItem>
                        <SelectItem value="latency">{t('apiKey.form.routingOptions.latency')}</SelectItem>
                        <SelectItem value="success">{t('apiKey.form.routingOptions.success')}</SelectItem>
                    </SelectContent>
                </Select>
                <div className="text-[11px] text-muted-foreground/80">{t('apiKey.form.routingPreferenceHint')}</div>
            </div>

            <div className="border-t border-border/50 pt-2">
                <button
                    type="button"
                    onClick={() => setShowAdvanced((v) => !v)}
                    className="flex w-full items-center justify-between text-xs font-medium text-muted-foreground hover:text-foreground"
                >
                    <span>{t('apiKey.form.advanced')}</span>
                    <span>{showAdvanced ? '−' : '+'}</span>
                </button>
                {showAdvanced && (
                    <div className="mt-2.5 space-y-2.5">
                        <div className="grid gap-1">
                            <label className="text-xs text-muted-foreground">{t('apiKey.form.allowedIPs')}</label>
                            <Input
                                value={allowedIPsInput}
                                onChange={(e) => {
                                    const raw = e.target.value;
                                    setAllowedIPsInput(raw);
                                    updateForm({ allowed_ips: raw.split(/[,\n\s]+/).map((s) => s.trim()).filter(Boolean) });
                                }}
                                placeholder="1.2.3.4, 10.0.0.0/8"
                                className="h-9 rounded-xl font-mono text-xs"
                                disabled={isPending}
                            />
                        </div>
                        {canManageChannelGroups && channelGroups.length > 0 && (
                            <>
                                <div className="grid gap-1">
                                    <label className="text-xs text-muted-foreground">{t('apiKey.form.allowedChannelGroups')}</label>
                                    <div className="flex flex-wrap gap-1.5">
                                        {channelGroups.map((cg) => {
                                            const ids = form.allowed_channel_group_ids ?? [];
                                            const active = ids.includes(cg.id);
                                            return (
                                                <button
                                                    key={`ak-allow-${cg.id}`}
                                                    type="button"
                                                    disabled={isPending}
                                                    onClick={() => updateForm({ allowed_channel_group_ids: toggleGroupID(ids, cg.id) })}
                                                    className={cn(
                                                        'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] transition-colors',
                                                        active
                                                            ? 'border-primary bg-primary/10 text-foreground font-medium'
                                                            : 'border-border/70 text-muted-foreground hover:text-foreground'
                                                    )}
                                                >
                                                    <span className="size-1.5 rounded-full shrink-0" style={{ backgroundColor: cg.color || '#3b82f6' }} />
                                                    {cg.name}
                                                </button>
                                            );
                                        })}
                                    </div>
                                </div>
                                <div className="grid gap-1">
                                    <label className="text-xs text-muted-foreground">{t('apiKey.form.excludedChannelGroups')}</label>
                                    <div className="flex flex-wrap gap-1.5">
                                        {channelGroups.map((cg) => {
                                            const ids = form.excluded_channel_group_ids ?? [];
                                            const active = ids.includes(cg.id);
                                            return (
                                                <button
                                                    key={`ak-excl-${cg.id}`}
                                                    type="button"
                                                    disabled={isPending}
                                                    onClick={() => updateForm({ excluded_channel_group_ids: toggleGroupID(ids, cg.id) })}
                                                    className={cn(
                                                        'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] transition-colors',
                                                        active
                                                            ? 'border-destructive bg-destructive/10 text-destructive font-medium'
                                                            : 'border-border/70 text-muted-foreground hover:text-foreground'
                                                    )}
                                                >
                                                    <span className="size-1.5 rounded-full shrink-0" style={{ backgroundColor: cg.color || '#3b82f6' }} />
                                                    {cg.name}
                                                </button>
                                            );
                                        })}
                                    </div>
                                </div>
                            </>
                        )}
                        <div className="grid gap-1">
                            <label className="text-xs text-muted-foreground">{t('apiKey.form.modelMapping')}</label>
                            <textarea
                                value={modelMappingInput}
                                onChange={(e) => {
                                    const raw = e.target.value;
                                    setModelMappingInput(raw);
                                    const mapping: Record<string, string> = {};
                                    for (const line of raw.split('\n')) {
                                        const idx = line.indexOf('=');
                                        if (idx > 0) {
                                            const k = line.slice(0, idx).trim();
                                            const v = line.slice(idx + 1).trim();
                                            if (k && v) mapping[k] = v;
                                        }
                                    }
                                    updateForm({ model_mapping: mapping });
                                }}
                                placeholder="claude-3-5-sonnet=claude-sonnet-4"
                                className="min-h-16 w-full rounded-xl border border-input bg-background px-3 py-2 font-mono text-xs"
                                disabled={isPending}
                            />
                        </div>
                        <div className="grid grid-cols-3 gap-2">
                            <div className="grid gap-1">
                                <label className="text-[11px] text-muted-foreground">RPM</label>
                                <Input
                                    type="number"
                                    min={0}
                                    value={form.rpm ?? 0}
                                    onChange={(e) => updateForm({ rpm: Math.max(0, Number(e.target.value) || 0) })}
                                    className="h-9 rounded-xl text-xs"
                                    disabled={isPending}
                                />
                            </div>
                            <div className="grid gap-1">
                                <label className="text-[11px] text-muted-foreground">TPM</label>
                                <Input
                                    type="number"
                                    min={0}
                                    value={form.tpm ?? 0}
                                    onChange={(e) => updateForm({ tpm: Math.max(0, Number(e.target.value) || 0) })}
                                    className="h-9 rounded-xl text-xs"
                                    disabled={isPending}
                                />
                            </div>
                            <div className="grid gap-1">
                                <label className="text-[11px] text-muted-foreground">{t('apiKey.form.concurrent')}</label>
                                <Input
                                    type="number"
                                    min={0}
                                    value={form.concurrent ?? 0}
                                    onChange={(e) => updateForm({ concurrent: Math.max(0, Number(e.target.value) || 0) })}
                                    className="h-9 rounded-xl text-xs"
                                    disabled={isPending}
                                />
                            </div>
                        </div>
                    </div>
                )}
            </div>

            <div className="flex items-center justify-between pt-1">
                <span className="text-xs text-muted-foreground">{t('apiKey.form.enabled')}</span>
                <Switch
                    checked={form.enabled ?? true}
                    onCheckedChange={(checked) => updateForm({ enabled: checked })}
                    disabled={isPending}
                />
            </div>

            <div className="flex gap-2 pt-2 mt-3">
                <button
                    type="button"
                    onClick={onClose}
                    disabled={isPending}
                    className="flex-1 h-9 flex items-center justify-center gap-1.5 rounded-xl bg-muted text-muted-foreground text-sm font-medium transition-all hover:bg-muted/80 active:scale-[0.98] disabled:opacity-50"
                >
                    <X className="size-4" />
                    {t('apiKey.form.cancel')}
                </button>
                <button
                    type="submit"
                    disabled={isPending || !form.name.trim()}
                    className="flex-1 h-9 flex items-center justify-center gap-1.5 rounded-xl bg-primary text-primary-foreground text-sm font-medium transition-all hover:bg-primary/90 active:scale-[0.98] disabled:opacity-50"
                >
                    {isPending ? <Loader className="size-4 animate-spin" /> : <Check className="size-4" />}
                    {submitLabel}
                </button>
            </div>
        </form>
    );
}

function APIKeyFormOverlay({
    layoutId,
    apiKey,
    isPending,
    submitLabel,
    onSubmit,
    onClose,
}: {
    layoutId: string;
    apiKey?: APIKey;
    isPending: boolean;
    submitLabel: string;
    onSubmit: (data: APIKeyFormData) => void;
    onClose: () => void;
}) {
    return (
        <motion.div
            layoutId={layoutId}
            className="fixed left-1/2 top-1/2 z-50 w-[min(420px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 bg-card p-5 rounded-3xl border border-border max-h-[85vh] overflow-y-auto overscroll-contain"
            transition={{ type: 'spring', stiffness: 400, damping: 30 }}
        >
            <APIKeyForm
                apiKey={apiKey}
                isPending={isPending}
                submitLabel={submitLabel}
                onSubmit={onSubmit}
                onClose={onClose}
            />
        </motion.div>
    );
}

// formatPlainMoney 计费金额可能不足 0.001, 与计费页同一口径(固定 6 位小数再截尾零)。
const formatUsageCost = formatPlainMoney;

// formatUsageCount 词元与请求数是整数, 只加千位分隔符。
function formatUsageCount(value: number): string {
    return value.toLocaleString('en-US');
}

// exportAPIKeyRecords 导出该 Key 的计费明细 CSV。
// 与计费页同一套下载方式: 走 api/client 的 downloadFile 才能带上验证头并处理 step-up。
// 不用 a 标签/window.open —— 那样越权校验与二次确认都带不上。
async function exportAPIKeyRecords(apiKeyID: number, onFailed: (message: string) => void) {
    const filter = { api_key_id: apiKeyID };
    try {
        await downloadFile(billingExportUrl(filter), `switchyard-apikey-${apiKeyID}.csv`);
    } catch (error) {
        // 用户取消密码确认 = 请求没发出去, 不必再报错。
        if (!isStepUpRequired(error)) onFailed(error instanceof Error ? error.message : String(error));
    }
}

// APIKeyUsageDaysChart 逐日请求数柱状图。
//
// 为什么单画请求数而不是请求数+费用双轴: 卡片只有 320px 宽, 双轴会把两套刻度挤到看不清;
// 费用与词元的窗口合计已经在上面两行数字里给了, 图只回答"哪天用了多少"这一个问题。
//
// height 预算 160px(任务给的硬上限): 容器 p-2(上下各 8) + 标题行(11px 字约 18) + 图 120 ≈ 154, 留 6px 余量。
// 弹窗最大 85vh, 上面已有两行数字与导出按钮, 图再高就会滚起来。
// 宽度必须 100% + ResponsiveContainer: 父级是固定宽度弹窗, 写死像素会在窄屏上溢出。
//
// 空态不在这里判断: 调用方先用 hasUsageSamples 分流, 这里只负责"有样本时怎么画",
// 免得"图表组件内部还有一个 if" 变成两处各判一次、迟早不一致。
function APIKeyUsageDaysChart({ days }: { days: APIKeyUsageReport['days'] }) {
    const t = useTranslations('setting');
    // useMemo 不是性能必需(最多 30 个点), 而是为了让"同一个 days 只算一次"成为事实:
    // 这个组件在 pending -> success 的两次渲染里会被调两次, 没必要重复加总四个词元桶。
    const data = useMemo(() => buildUsageChartData(days), [days]);

    return (
        <div className="rounded-xl bg-muted/40 p-2" data-testid="apikey-usage-days-chart">
            <div className="mb-1 flex items-center gap-1 text-[11px] text-muted-foreground">
                <ChartColumn className="size-3" />
                {t('apiKey.usage.daysChart')}
            </div>
            {/* 不挂 Tooltip: 图里只有请求数一条序列, 悬浮提示会把 8 个后端字段全列一遍(含退费),
                在 320px 宽的气泡里挤成一片; 数字的准确值上面两行已经给了, 这张图只回答"哪天多"。 */}
            <div style={{ width: '100%', height: 120 }}>
                <ResponsiveContainer width="100%" height="100%">
                    <BarChart data={data} margin={{ top: 4, right: 4, bottom: 0, left: -18 }}>
                        {/* 只留横向细网格: 纵向网格在 30 根柱子下会变成一片竖线, 反而看不清柱。 */}
                        <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" vertical={false} />
                        {/* 标签在 buildUsageChartData 里已经转成 MM-DD(带格式校验, 见 usageDayLabel),
                            这里直接用, 不再二次切片 —— 二次处理只会让"格式异常时原样返回"那条兜底失效。
                            30 天全显示会挤成一团, 交给 interval 让 recharts 自动抽稀首尾。 */}
                        <XAxis dataKey="label" tick={{ fontSize: 9 }} stroke="hsl(var(--muted-foreground))"
                            interval="preserveStartEnd" />
                        <YAxis width={28} tick={{ fontSize: 9 }} stroke="hsl(var(--muted-foreground))" allowDecimals={false} />
                        <Bar dataKey="request_count" fill="hsl(var(--primary))" radius={[2, 2, 0, 0]} />
                    </BarChart>
                </ResponsiveContainer>
            </div>
        </div>
    );
}

// APIKeyUsageSection 渲染该 Key 的持久化用量: 最近 30 天 / 累计 / 退费提示 / 留存脚注 / 明细导出。
// 单独成组件的理由有二:
//   1. 只有在这里 hook 的 data 才是局部变量, TS 能把"有数据"这一支收窄——放在父组件用布尔别名收窄不了;
//   2. 内存实时计数(父组件上方 6 格)与这段的加载/失败状态互不相干, 一个失败不该让另一个消失。
export function APIKeyUsageSection({ apiKey }: { apiKey: APIKey }) {
    const t = useTranslations('setting');
    const usageQuery = useAPIKeyUsage(apiKey.id);
    const usage = usageQuery.data;
    // chartDays 在 usage 存在时才有意义; 空值走下面的三态分支, 不到这里。
    const chartDays = usage ? usageDaysSince(usage.days, usage.recent_from) : [];

    // usageRow 渲染一个窗口的用量。卡片只有 320px 宽, 三列并排会把数字挤成难读的一串,
    // 因此按"标签在左、数值在右"逐行排: 三行固定高度, 两个窗口叠起来高度也可预期。
    // 调用方保证 totals 存在; 缺失的整段数据走下面的三态分支, 绝不在这里补 0。
    const usageRow = (label: string, totals: APIKeyUsageTotals) => (
        <div className="rounded-xl bg-muted/40 p-2.5">
            <div className="mb-1 text-xs text-muted-foreground">{label}</div>
            <dl className="space-y-0.5 text-xs">
                <div className="flex items-center justify-between gap-2">
                    <dt className="text-muted-foreground">{t('apiKey.usage.requests')}</dt>
                    <dd className="font-medium tabular-nums">{formatUsageCount(totals.request_count)}</dd>
                </div>
                <div className="flex items-center justify-between gap-2">
                    <dt className="text-muted-foreground">{t('apiKey.usage.tokens')}</dt>
                    <dd className="font-medium tabular-nums">{formatUsageCount(apiKeyUsageTokens(totals))}</dd>
                </div>
                <div className="flex items-center justify-between gap-2">
                    <dt className="text-muted-foreground">{t('apiKey.usage.cost')}</dt>
                    <dd className="font-medium tabular-nums">${formatUsageCost(totals.user_cost)}</dd>
                </div>
            </dl>
        </div>
    );

    return (
        <div className="mt-4 border-t border-border/60 pt-3">
            <div className="mb-2 text-xs font-medium text-card-foreground">{t('apiKey.usage.title')}</div>
            {usageQuery.isPending ? (
                <div className="flex items-center gap-2 text-xs text-muted-foreground">
                    <Loader className="size-3.5 animate-spin" />
                    {t('apiKey.usage.loading')}
                </div>
            ) : usageQuery.isError ? (
                <div className="text-xs text-destructive">{t('apiKey.usage.loadFailed')}</div>
            ) : !usage || usage.coverage_start === '' ? (
                // coverage_start 为空 = 窗口内没有任何记录。这与"用量为 0"是两件事, 必须分开表达。
                <div className="text-xs text-muted-foreground">{t('apiKey.usage.noData')}</div>
            ) : (
                <div className="space-y-2">
                    {usageRow(t('apiKey.usage.recent'), usage.recent)}
                    {usageRow(t('apiKey.usage.total'), usage.total)}
                    {/* 逐日图。
                        窗口用 usage.recent_from 收到"最近 30 天": days 覆盖的是整个查询窗口
                        (默认终身), 把几百个日桶塞进 320px 宽会把每根柱子压到不足 1 像素,
                        而标题(三语)写的就是最近 30 天 —— 画出来的范围必须与标题一致。
                        全零的最近 30 天走下面那一档"无样本"空态, 而不是画一条贴着 0 的柱子:
                        那条柱子看起来与"这天用量很低"一模一样, 真相却是这 30 天里一次调用都没有。
                        上方两行数字不受影响, "终身"合计仍照实显示 —— 这是真实结论, 不是把没取到画成 0。 */}
                    {hasUsageSamples(chartDays) ? (
                        <APIKeyUsageDaysChart days={chartDays} />
                    ) : (
                        // 有数据、但每一天的请求数与费用都是零: 这一档不画图, 换成一句话。
                        //
                        // 文案复用 noData(该窗口内暂无用量): 这一档的真相正是"窗口里有日桶、但一次调用都没有",
                        // 与上面那档(coverage_start 为空 = 一条记录都没有)对用户是同一个结论 —— 这段时间没用过。
                        // 不复用就得新增一个 locale 键, 而 locales 由 Lead 独占; 若 Lead 认为两档需要不同措辞,
                        // 加一个键后把这里换掉即可, 结构与四态判定都不用动。
                        <div className="rounded-xl bg-muted/40 p-2.5 text-[11px] text-muted-foreground" data-testid="apikey-usage-days-empty">
                            {t('apiKey.usage.noData')}
                        </div>
                    )}
                    {usage.total.refunded_records > 0 && (
                        <div className="text-[11px] text-muted-foreground">
                            {t('apiKey.usage.refunded', {
                                count: usage.total.refunded_records,
                                amount: formatUsageCost(usage.total.refunded_user_cost),
                            })}
                        </div>
                    )}
                    <div className="text-[11px] text-muted-foreground/80">
                        {t('apiKey.usage.retention', { days: usage.retention_days })}
                    </div>
                </div>
            )}
            <button
                type="button"
                onClick={() => void exportAPIKeyRecords(apiKey.id, (message) =>
                    toast.error(t('apiKey.usage.exportFailed'), { description: message }))}
                className="mt-3 flex h-8 w-full items-center justify-center gap-1.5 rounded-xl bg-muted text-muted-foreground text-xs font-medium transition-colors hover:bg-muted/80 active:scale-[0.98]"
            >
                <Download className="size-3.5" />
                {t('apiKey.usage.export')}
            </button>
        </div>
    );
}

function APIKeyStatsCard({
    layoutId,
    apiKey,
    onClose,
}: {
    layoutId: string;
    apiKey: APIKey;
    onClose: () => void;
}) {
    const t = useTranslations('setting');
    const { data: statsList = [] } = useStatsAPIKey();
    const stats = statsList.find((s) => s.api_key_id === apiKey.id);

    return (
        <motion.div
            layoutId={layoutId}
            className="fixed left-1/2 top-1/2 z-50 w-[min(320px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex flex-col bg-card p-5 rounded-3xl border border-border max-h-[85vh] overflow-y-auto overscroll-contain"
            transition={{ type: 'spring', stiffness: 400, damping: 30 }}
        >
            <div className="flex items-center justify-between gap-2 mb-3">
                <h3 className="text-sm font-semibold text-card-foreground line-clamp-1">
                    {apiKey.name}
                </h3>
                <button
                    type="button"
                    onClick={onClose}
                    className="size-8 flex items-center justify-center rounded-lg bg-muted text-muted-foreground transition-colors hover:bg-muted/80"
                >
                    <X className="size-4" />
                </button>
            </div>

            {!stats ? (
                <div className="text-sm text-muted-foreground">{t('apiKey.stats.noData')}</div>
            ) : (
                <div className="grid grid-cols-2 gap-3 text-sm">
                    <div className="rounded-lg bg-muted/40 p-3">
                        <div className="text-xs text-muted-foreground">{t('apiKey.stats.inputToken')}</div>
                        <div className="font-medium tabular-nums">
                            {stats.input_token.formatted.value}
                            {stats.input_token.formatted.unit}
                        </div>
                    </div>
                    <div className="rounded-lg bg-muted/40 p-3">
                        <div className="text-xs text-muted-foreground">{t('apiKey.stats.outputToken')}</div>
                        <div className="font-medium tabular-nums">
                            {stats.output_token.formatted.value}
                            {stats.output_token.formatted.unit}
                        </div>
                    </div>
                    <div className="rounded-lg bg-muted/40 p-3">
                        <div className="text-xs text-muted-foreground">{t('apiKey.stats.inputCost')}</div>
                        <div className="font-medium tabular-nums">
                            {stats.input_cost.formatted.value}
                            {stats.input_cost.formatted.unit}
                        </div>
                    </div>
                    <div className="rounded-lg bg-muted/40 p-3">
                        <div className="text-xs text-muted-foreground">{t('apiKey.stats.outputCost')}</div>
                        <div className="font-medium tabular-nums">
                            {stats.output_cost.formatted.value}
                            {stats.output_cost.formatted.unit}
                        </div>
                    </div>
                    <div className="rounded-lg bg-muted/40 p-3">
                        <div className="text-xs text-muted-foreground">{t('apiKey.stats.requestSuccess')}</div>
                        <div className="font-medium tabular-nums">
                            {stats.request_success.formatted.value}
                            {stats.request_success.formatted.unit}
                        </div>
                    </div>
                    <div className="rounded-lg bg-muted/40 p-3">
                        <div className="text-xs text-muted-foreground">{t('apiKey.stats.requestFailed')}</div>
                        <div className="font-medium tabular-nums">
                            {stats.request_failed.formatted.value}
                            {stats.request_failed.formatted.unit}
                        </div>
                    </div>
                </div>
            )}

            {/* 持久化用量: 上面 6 格是内存实时计数, 进程重启会丢一段; 这一段来自落库报表, 有留存口径。 */}
            <APIKeyUsageSection apiKey={apiKey} />
        </motion.div>
    );
}

function APIKeyKeyItem({
    apiKey,
    statsLayoutId,
    editLayoutId,
    deleteLayoutId,
    onViewStats,
    onQuickstart,
    onRotate,
    onEdit,
    onDelete,
    isDeleting,
}: {
    apiKey: APIKey;
    statsLayoutId: string;
    editLayoutId: string;
    deleteLayoutId: string;
    onViewStats: () => void;
    onQuickstart: () => void;
    onRotate: () => void;
    onEdit: () => void;
    onDelete: () => void;
    isDeleting: boolean;
}) {
    const t = useTranslations('setting');
    const [confirmDelete, setConfirmDelete] = useState(false);
    const hasActiveGrace = Boolean(apiKey.previous_key_expire_at && apiKey.previous_key_expire_at * 1000 > Date.now());

    return (
        <motion.div
            layout
            exit={{ opacity: 0, scale: 0.95, transition: { duration: 0.2 } }}
            transition={{ type: 'spring', stiffness: 500, damping: 30 }}
            className="group relative flex items-center justify-between gap-3 p-3 rounded-xl bg-muted/50 overflow-hidden origin-top"
        >
            <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5 min-w-0">
                    <span className="block text-sm font-medium truncate">{apiKey.name}</span>
                    {hasActiveGrace && (
                        <Badge variant="outline" className="shrink-0 border-amber-500/40 bg-amber-500/10 px-1.5 py-0 text-[10px] text-amber-700 dark:text-amber-300">
                            {t('apiKey.rotate.graceBadge')}
                        </Badge>
                    )}
                </div>
                {/*列表只给掩码片段: 明文签发后不再出现, 也不提供复制。 */}
                <code className="block truncate font-mono text-xs text-muted-foreground">
                    {maskAPIKey(apiKey.key_prefix, apiKey.key_last4)}
                </code>
            </div>

            <div className="flex items-center gap-1.5">
                <button
                    type="button"
                    onClick={onQuickstart}
                    title={t('apiKey.quickstart.title')}
                    aria-label={t('apiKey.quickstart.title')}
                    className="flex size-8 items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground active:scale-95"
                >
                    <Terminal className="size-4" />
                </button>
                <button
                    type="button"
                    onClick={onRotate}
                    title={t('apiKey.rotate.title')}
                    aria-label={t('apiKey.rotate.title')}
                    className="flex size-8 items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground active:scale-95"
                >
                    <RefreshCw className="size-4" />
                </button>
                <motion.button
                    type="button"
                    layoutId={statsLayoutId}
                    onClick={onViewStats}
                    className="flex size-8 items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground active:scale-95"
                >
                    <Info className="size-4" />
                </motion.button>
                <motion.button
                    type="button"
                    layoutId={editLayoutId}
                    onClick={onEdit}
                    className="flex size-8 items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground active:scale-95"
                >
                    <Pencil className="size-4" />
                </motion.button>
                {!confirmDelete && (
                    <motion.button
                        layoutId={deleteLayoutId}
                        onClick={() => setConfirmDelete(true)}
                        className="flex size-8 items-center justify-center rounded-lg bg-destructive/10 text-destructive transition-colors hover:bg-destructive hover:text-destructive-foreground"
                    >
                        <Trash2 className="size-4" />
                    </motion.button>
                )}
            </div>

            <AnimatePresence>
                {confirmDelete && (
                    <motion.div
                        layoutId={deleteLayoutId}
                        className="absolute inset-0 flex items-center justify-center gap-2 bg-destructive p-3 rounded-xl"
                        transition={{ type: 'spring', stiffness: 400, damping: 30 }}
                    >
                        <button
                            onClick={() => setConfirmDelete(false)}
                            className="flex size-8 items-center justify-center rounded-lg bg-destructive-foreground/20 text-destructive-foreground transition-all hover:bg-destructive-foreground/30 active:scale-95"
                        >
                            <X className="size-4" />
                        </button>
                        <button
                            onClick={onDelete}
                            disabled={isDeleting}
                            className="flex-1 h-8 flex items-center justify-center gap-1.5 rounded-lg bg-destructive-foreground text-destructive text-sm font-medium transition-all hover:bg-destructive-foreground/90 active:scale-[0.98] disabled:opacity-50"
                        >
                            <Trash2 className="size-3.5" />
                            {isDeleting ? '...' : t('apiKey.form.confirm')}
                        </button>
                    </motion.div>
                )}
            </AnimatePresence>
        </motion.div>
    );
}

/**
 * 创建成功后的「一次性展示」: 明文只在这一刻存在, 复制保存后即关闭, 页面此后只留掩码。
 */
function APIKeyCreatedCard({ apiKey, onClose }: { apiKey: APIKey; onClose: () => void }) {
    const t = useTranslations('setting');
    const [showQuickstart, setShowQuickstart] = useState(true);
    return (
        <motion.div
            initial={{ opacity: 0, scale: 0.95 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.95, transition: { duration: 0.2 } }}
            transition={{ type: 'spring', stiffness: 400, damping: 30 }}
            className="fixed left-1/2 top-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[min(560px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col gap-3 overflow-y-auto rounded-3xl border border-border bg-card p-5 shadow-2xl"
        >
            <div className="flex items-center gap-2">
                <KeyRound className="size-4 text-primary" />
                <h3 className="text-sm font-semibold text-card-foreground">{t('apiKey.created.title')}</h3>
            </div>

            <div className="flex items-center gap-2 rounded-xl border border-border/50 bg-muted/40 p-3">
                <code className="flex-1 select-all break-all font-mono text-xs text-foreground">
                    {apiKey.api_key}
                </code>
                <CopyIconButton
                    text={apiKey.api_key ?? ''}
                    className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary transition-all hover:bg-primary hover:text-primary-foreground active:scale-95"
                    copyIconClassName="size-4"
                    checkIconClassName="size-4"
                />
            </div>

            <p className="text-xs text-muted-foreground">{t('apiKey.created.warning')}</p>

            <button
                type="button"
                onClick={() => setShowQuickstart((prev) => !prev)}
                className="flex items-center justify-between rounded-xl border border-border/60 bg-muted/30 px-3 py-2 text-xs font-medium text-foreground transition-colors hover:bg-muted/60"
            >
                <span className="flex items-center gap-1.5">
                    <Terminal className="size-3.5 text-primary" />
                    {t('apiKey.quickstart.title')}
                </span>
                <span className="text-muted-foreground">{showQuickstart ? '−' : '+'}</span>
            </button>

            {showQuickstart && (
                <APIKeyQuickstart
                    inline
                    apiKeyValue={apiKey.api_key}
                    defaultModel={apiKey.supported_models?.[0]}
                />
            )}

            <button
                type="button"
                onClick={onClose}
                className="h-9 w-full flex items-center justify-center gap-1.5 rounded-xl bg-primary text-primary-foreground text-sm font-medium transition-all hover:bg-primary/90 active:scale-[0.98]"
            >
                <Check className="size-4" />
                {t('apiKey.created.done')}
            </button>
        </motion.div>
    );
}

function APIKeyPanelBase({
    idPrefix,
    containerClassName,
    listClassName,
    renderHeaderExtra,
}: {
    idPrefix: string;
    containerClassName: string;
    listClassName: string;
    renderHeaderExtra?: (ctx: {
        disabled: boolean;
    }) => React.ReactNode;
}) {
    const t = useTranslations('setting');
    const { data: apiKeys, isLoading: apiKeysLoading, error: apiKeysError } = useAPIKeyList();
    const createAPIKey = useCreateAPIKey();
    const updateAPIKey = useUpdateAPIKey();
    const deleteAPIKey = useDeleteAPIKey();
    const rotateAPIKey = useRotateAPIKey();

    const instanceId = useId();
    const addLayoutId = `add-btn-${idPrefix}-${instanceId}`;
    const statsPrefix = `${idPrefix}-stats-${instanceId}`;
    const editPrefix = `${idPrefix}-edit-${instanceId}`;
    const deletePrefix = `${idPrefix}-delete-`;

    const [isAdding, setIsAdding] = useState(false);
    const [createdKey, setCreatedKey] = useState<APIKey | null>(null);
    const [quickstartKey, setQuickstartKey] = useState<APIKey | null>(null);
    const [rotatingKey, setRotatingKey] = useState<APIKey | null>(null);
    const [rotateGrace, setRotateGrace] = useState('60');
    const [viewingStats, setViewingStats] = useState<APIKey | null>(null);
    const [editingKey, setEditingKey] = useState<APIKey | null>(null);
    const [deletingId, setDeletingId] = useState<number | null>(null);

    const apiKeyList = apiKeys ?? [];

    const handleDelete = (id: number) => {
        setDeletingId(id);
        deleteAPIKey.mutate(id, {
            onSuccess: () => {
                toast.success(t('apiKey.toast.deleteSuccess'));
            },
            onError: (error) => {
                const msg = error instanceof Error ? error.message : undefined;
                toast.error(t('apiKey.toast.deleteError'), { description: msg });
            },
            onSettled: () => setDeletingId((cur) => (cur === id ? null : cur)),
        });
    };

    const closeAllOverlays = () => {
        setIsAdding(false);
        setCreatedKey(null);
        setQuickstartKey(null);
        setRotatingKey(null);
        setViewingStats(null);
        setEditingKey(null);
    };

    const handleRotate = () => {
        if (!rotatingKey) return;
        const graceMinutes = Number(rotateGrace);
        rotateAPIKey.mutate({ id: rotatingKey.id, grace_minutes: Number.isFinite(graceMinutes) ? graceMinutes : 60 }, {
            onSuccess: (rotated) => {
                setRotatingKey(null);
                if (rotated?.api_key) {
                    setCreatedKey({ ...rotated });
                    rotated.api_key = undefined;
                    rotateAPIKey.reset();
                }
                toast.success(t('apiKey.rotate.success'));
            },
            onError: (error) => {
                toast.error(error instanceof Error ? error.message : t('apiKey.rotate.failed'));
            },
        });
    };

    const disabledHeaderActions = createAPIKey.isPending || isAdding || !!viewingStats || !!editingKey || !!quickstartKey;

    const handleCreate = (data: APIKeyFormData) => {
        createAPIKey.mutate(toAPIKeyCreatePayload(data), {
            onSuccess: (created) => {
                setIsAdding(false);
                if (created?.api_key) {
                    // 明文只有这一次: 当场弹出供复制保存, 关闭后任何接口都拿不回来。
                    setCreatedKey({ ...created });
                    // Keep the one-time value solely in dialog state, not TanStack mutation data.
                    created.api_key = undefined;
                    createAPIKey.reset();
                } else {
                    toast.success(t('apiKey.toast.createSuccess'));
                }
            },
            onError: (error) => {
                const msg = error instanceof Error ? error.message : undefined;
                toast.error(t('apiKey.toast.createError'), { description: msg });
            },
        });
    };

    const handleUpdate = (apiKey: APIKey, data: APIKeyFormData) => {
        updateAPIKey.mutate(toAPIKeyUpdatePayload(apiKey.id, data), {
            onSuccess: () => {
                toast.success(t('apiKey.toast.updateSuccess'));
                setEditingKey(null);
            },
            onError: (error) => {
                const msg = error instanceof Error ? error.message : undefined;
                toast.error(t('apiKey.toast.updateError'), { description: msg });
            },
        });
    };

    return (
        <div className={containerClassName}>
            <div className="flex items-center justify-between gap-3">
                <h2 className="text-lg font-bold text-card-foreground flex items-center gap-2">
                    <KeyRound className="h-5 w-5" />
                    {t('apiKey.title')}
                </h2>
                <div className="flex items-center gap-2">
                    <motion.button
                        layoutId={addLayoutId}
                        type="button"
                        onClick={() => setIsAdding(true)}
                        disabled={disabledHeaderActions}
                        className="h-9 w-9 flex items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted disabled:opacity-50"
                    >
                        <Plus className="size-4" />
                    </motion.button>
                    {renderHeaderExtra?.({ disabled: disabledHeaderActions })}
                </div>
            </div>

            <AnimatePresence>
                {isAdding && (
                    <APIKeyFormOverlay
                        layoutId={addLayoutId}
                        isPending={createAPIKey.isPending}
                        submitLabel={t('apiKey.form.create')}
                        onSubmit={handleCreate}
                        onClose={() => setIsAdding(false)}
                    />
                )}
            </AnimatePresence>

            <AnimatePresence>
                {createdKey && (
                    <APIKeyCreatedCard
                        apiKey={createdKey}
                        onClose={() => {
                            setCreatedKey(null);
                            toast.success(t('apiKey.toast.createSuccess'));
                        }}
                    />
                )}
            </AnimatePresence>

            <AnimatePresence>
                {viewingStats && (
                    <APIKeyStatsCard
                        layoutId={`${statsPrefix}-${viewingStats.id}`}
                        apiKey={viewingStats}
                        onClose={() => setViewingStats(null)}
                    />
                )}
            </AnimatePresence>

            <AnimatePresence>
                {editingKey && (
                    <APIKeyFormOverlay
                        layoutId={`${editPrefix}-${editingKey.id}`}
                        apiKey={editingKey}
                        isPending={updateAPIKey.isPending}
                        submitLabel={t('apiKey.form.save')}
                        onSubmit={(data) => handleUpdate(editingKey, data)}
                        onClose={() => setEditingKey(null)}
                    />
                )}
            </AnimatePresence>

            <AnimatePresence>
                {rotatingKey && (
                    <motion.div
                        initial={{ opacity: 0, scale: 0.96 }}
                        animate={{ opacity: 1, scale: 1 }}
                        exit={{ opacity: 0, scale: 0.96, transition: { duration: 0.18 } }}
                        className="fixed left-1/2 top-1/2 z-50 w-[min(420px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 space-y-3 rounded-3xl border border-border bg-card p-5 shadow-2xl"
                    >
                        <div className="flex items-center gap-2">
                            <RefreshCw className="size-4 text-primary" />
                            <h3 className="text-sm font-semibold">{t('apiKey.rotate.title')}</h3>
                        </div>
                        <p className="text-xs text-muted-foreground">{t('apiKey.rotate.desc', { name: rotatingKey.name })}</p>
                        <div className="grid gap-1">
                            <label className="text-xs text-muted-foreground">{t('apiKey.rotate.graceLabel')}</label>
                            <Select value={rotateGrace} onValueChange={setRotateGrace}>
                                <SelectTrigger className="h-9 rounded-xl"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="0">{t('apiKey.rotate.graceImmediate')}</SelectItem>
                                    <SelectItem value="60">{t('apiKey.rotate.grace1h')}</SelectItem>
                                    <SelectItem value="1440">{t('apiKey.rotate.grace24h')}</SelectItem>
                                    <SelectItem value="10080">{t('apiKey.rotate.grace7d')}</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>
                        <div className="flex gap-2 pt-1">
                            <button
                                type="button"
                                onClick={() => setRotatingKey(null)}
                                className="flex-1 h-9 rounded-xl bg-muted text-sm font-medium text-muted-foreground hover:bg-muted/80"
                            >
                                {t('apiKey.form.cancel')}
                            </button>
                            <button
                                type="button"
                                onClick={handleRotate}
                                disabled={rotateAPIKey.isPending}
                                className="flex-1 h-9 rounded-xl bg-primary text-sm font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
                            >
                                {rotateAPIKey.isPending ? '...' : t('apiKey.rotate.confirm')}
                            </button>
                        </div>
                    </motion.div>
                )}
            </AnimatePresence>

            <AnimatePresence>
                {quickstartKey && (
                    <motion.div
                        initial={{ opacity: 0, scale: 0.96 }}
                        animate={{ opacity: 1, scale: 1 }}
                        exit={{ opacity: 0, scale: 0.96, transition: { duration: 0.18 } }}
                        className="fixed left-1/2 top-1/2 z-50 max-h-[calc(100dvh-2rem)] w-[min(560px,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 overflow-y-auto rounded-3xl border border-border bg-card p-5 shadow-2xl"
                    >
                        <APIKeyQuickstart
                            apiKeyName={quickstartKey.name}
                            defaultModel={quickstartKey.supported_models?.[0]}
                            onClose={() => setQuickstartKey(null)}
                        />
                    </motion.div>
                )}
            </AnimatePresence>

            <div className={listClassName}>
                {apiKeysLoading ? (
                    <div className="h-full flex items-center justify-center text-sm text-muted-foreground">
                        <Loader className="size-4 animate-spin" />
                    </div>
                ) : apiKeysError ? (
                    <div className="h-full flex items-center justify-center text-sm text-destructive">
                        {t('apiKey.loadFailed')}
                    </div>
                ) : apiKeys?.length === 0 ? (
                    <div className="h-full flex items-center justify-center text-sm text-muted-foreground">
                        {t('apiKey.empty')}
                    </div>
                ) : (
                    <AnimatePresence>
                        {apiKeyList.map((apiKey) => {
                            const statsLayoutId = `${statsPrefix}-${apiKey.id}`;
                            const editLayoutId = `${editPrefix}-${apiKey.id}`;
                            const deleteLayoutId = `${deletePrefix}${apiKey.id}`;
                            return (
                                <APIKeyKeyItem
                                    key={apiKey.id}
                                    apiKey={apiKey}
                                    statsLayoutId={statsLayoutId}
                                    editLayoutId={editLayoutId}
                                    deleteLayoutId={deleteLayoutId}
                                    onViewStats={() => {
                                        closeAllOverlays();
                                        setViewingStats(apiKey);
                                    }}
                                    onQuickstart={() => {
                                        closeAllOverlays();
                                        setQuickstartKey(apiKey);
                                    }}
                                    onRotate={() => {
                                        closeAllOverlays();
                                        setRotateGrace('60');
                                        setRotatingKey(apiKey);
                                    }}
                                    onEdit={() => {
                                        closeAllOverlays();
                                        setEditingKey(apiKey);
                                    }}
                                    onDelete={() => handleDelete(apiKey.id)}
                                    isDeleting={deleteAPIKey.isPending && deletingId === apiKey.id}
                                />
                            );
                        })}
                    </AnimatePresence>
                )}
            </div>
        </div>
    );
}

function APIKeyDialogPanel() {
    const { setIsOpen } = useMorphingDialog();
    return (
        <APIKeyPanelBase
            idPrefix="apikey-dialog"
            containerClassName="rounded-3xl border border-border bg-card p-6 space-y-5 relative w-screen max-w-full md:max-w-xl"
            listClassName="space-y-2 h-[calc(100dvh-10rem)] overflow-y-auto"
            renderHeaderExtra={() => (
                <button
                    type="button"
                    onClick={() => setIsOpen(false)}
                    className="h-9 w-9 flex items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted"
                >
                    <X className="size-4" />
                </button>
            )}
        />
    );
}

export function SettingAPIKey() {
    return (
        <APIKeyPanelBase
            idPrefix="apikey"
            containerClassName="w-full rounded-3xl border border-border bg-card p-6 space-y-5 relative"
            listClassName="space-y-2"
            renderHeaderExtra={({ disabled }) => (
                <MorphingDialog>
                    {disabled ? (
                        <button
                            type="button"
                            disabled
                            className="h-9 w-9 flex items-center justify-center rounded-lg bg-muted/60 text-muted-foreground opacity-50"
                        >
                            <Maximize2 className="size-4" />
                        </button>
                    ) : (
                        <MorphingDialogTrigger className="h-9 w-9 flex items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted">
                            <Maximize2 className="size-4" />
                        </MorphingDialogTrigger>
                    )}
                    <MorphingDialogContainer>
                        <MorphingDialogContent className="relative">
                            <APIKeyDialogPanel />
                        </MorphingDialogContent>
                    </MorphingDialogContainer>
                </MorphingDialog>
            )}
        />
    );
}

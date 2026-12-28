import { useState } from 'react';
import { useTranslations } from 'use-intl';
import { Loader2, Package, Plus, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import {
    useAdminGrantQuotaPack,
    useAdminQuotaPackPlans,
    useCreateQuotaPackPlan,
    useDeleteQuotaPackPlan,
    useUpdateQuotaPackPlan,
    type QuotaPackPlan,
} from '@/api/quota-pack';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { formatAmount } from '@/lib/format';

export function SettingQuotaPacks() {
    const t = useTranslations('setting');
    const plansQuery = useAdminQuotaPackPlans();
    const createPlan = useCreateQuotaPackPlan();
    const updatePlan = useUpdateQuotaPackPlan();
    const deletePlan = useDeleteQuotaPackPlan();
    const grantPack = useAdminGrantQuotaPack();

    const [name, setName] = useState('');
    const [description, setDescription] = useState('');
    const [price, setPrice] = useState('9.9');
    const [quotaAmount, setQuotaAmount] = useState('25');
    const [durationDays, setDurationDays] = useState('30');
    const [dailyLimit, setDailyLimit] = useState('0');
    const [allowedModels, setAllowedModels] = useState('');
    const [discountRatio, setDiscountRatio] = useState('1');
    const [grantTier, setGrantTier] = useState('');
    const [grantUserId, setGrantUserId] = useState('');
    const [grantPlanId, setGrantPlanId] = useState('');

    const plans = plansQuery.data?.items ?? [];

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!name.trim()) return;
        try {
            await createPlan.mutateAsync({
                name: name.trim(),
                description: description.trim(),
                price: parseFloat(price) || 0,
                quota_amount: parseFloat(quotaAmount) || 10,
                duration_days: parseInt(durationDays, 10) || 30,
                daily_limit: parseFloat(dailyLimit) || 0,
                allowed_models: allowedModels
                    .split(',')
                    .map((s) => s.trim())
                    .filter(Boolean),
                discount_ratio: parseFloat(discountRatio) || 1,
                grant_tier: grantTier.trim(),
                enabled: true,
                sort_order: plans.length,
            });
            setName('');
            setDescription('');
            setAllowedModels('');
            toast.success(t('quotaPacks.created'));
        } catch (err) {
            toast.error(t('quotaPacks.createFailed'), {
                description: err instanceof Error ? err.message : undefined,
            });
        }
    };

    const handleToggleEnabled = async (plan: QuotaPackPlan) => {
        try {
            await updatePlan.mutateAsync({
                id: plan.id,
                input: {
                    name: plan.name,
                    description: plan.description,
                    price: plan.price,
                    quota_amount: plan.quota_amount,
                    duration_days: plan.duration_days,
                    daily_limit: plan.daily_limit,
                    allowed_models: plan.allowed_models ?? [],
                    enabled: !plan.enabled,
                    sort_order: plan.sort_order,
                },
            });
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('quotaPacks.createFailed'));
        }
    };

    const handleDelete = async (id: number) => {
        try {
            await deletePlan.mutateAsync(id);
            toast.success(t('quotaPacks.deleted'));
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('quotaPacks.createFailed'));
        }
    };

    const handleGrant = async (e: React.FormEvent) => {
        e.preventDefault();
        const uid = parseInt(grantUserId, 10);
        const pid = parseInt(grantPlanId || String(plans[0]?.id ?? 0), 10);
        if (!uid || !pid) return;
        try {
            await grantPack.mutateAsync({ userId: uid, planId: pid });
            setGrantUserId('');
            toast.success(t('quotaPacks.granted'));
        } catch (err) {
            toast.error(t('quotaPacks.grantFailed'), {
                description: err instanceof Error ? err.message : undefined,
            });
        }
    };

    return (
        <div className="w-full space-y-4 rounded-3xl border border-border bg-card p-6">
            <div className="flex items-center gap-2">
                <Package className="size-5 text-primary" />
                <h2 className="text-lg font-bold text-card-foreground">{t('quotaPacks.title')}</h2>
            </div>

            <form onSubmit={(e) => void handleCreate(e)} className="grid grid-cols-1 gap-2.5 rounded-2xl border border-border/60 bg-muted/25 p-3 sm:grid-cols-2">
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.name')}</Label>
                    <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('quotaPacks.namePlaceholder')} className="h-8 rounded-xl text-xs" required />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.description')}</Label>
                    <Input value={description} onChange={(e) => setDescription(e.target.value)} placeholder={t('quotaPacks.descPlaceholder')} className="h-8 rounded-xl text-xs" />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.price')}</Label>
                    <Input type="number" step="0.01" min="0" value={price} onChange={(e) => setPrice(e.target.value)} className="h-8 rounded-xl text-xs" required />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.quotaAmount')}</Label>
                    <Input type="number" step="0.01" min="0.01" value={quotaAmount} onChange={(e) => setQuotaAmount(e.target.value)} className="h-8 rounded-xl text-xs" required />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.durationDays')}</Label>
                    <Input type="number" min="1" value={durationDays} onChange={(e) => setDurationDays(e.target.value)} className="h-8 rounded-xl text-xs" required />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.dailyLimit')}</Label>
                    <Input type="number" step="0.01" min="0" value={dailyLimit} onChange={(e) => setDailyLimit(e.target.value)} className="h-8 rounded-xl text-xs" />
                </div>
                <div className="space-y-1 sm:col-span-2">
                    <Label className="text-xs">{t('quotaPacks.allowedModels')}</Label>
                    <Input value={allowedModels} onChange={(e) => setAllowedModels(e.target.value)} placeholder={t('quotaPacks.allowedModelsPlaceholder')} className="h-8 rounded-xl text-xs" />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.discountRatio')}</Label>
                    <Input type="number" step="0.01" min="0.01" max="1" value={discountRatio} onChange={(e) => setDiscountRatio(e.target.value)} className="h-8 rounded-xl text-xs" />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('quotaPacks.grantTier')}</Label>
                    <Input value={grantTier} onChange={(e) => setGrantTier(e.target.value)} placeholder="pro / enterprise" className="h-8 rounded-xl text-xs" />
                </div>
                <div className="sm:col-span-2">
                    <Button type="submit" size="sm" className="h-8 rounded-xl text-xs" disabled={createPlan.isPending}>
                        {createPlan.isPending ? <Loader2 className="size-3.5 animate-spin" /> : <Plus className="size-3.5" />}
                        {t('quotaPacks.addPlan')}
                    </Button>
                </div>
            </form>

            {plans.length > 0 && (
                <div className="space-y-2">
                    {plans.map((plan) => (
                        <div
                            key={plan.id}
                            className="flex flex-wrap items-center justify-between gap-2 rounded-2xl bg-muted/40 px-3 py-2 text-xs"
                        >
                            <div className="min-w-0 flex-1">
                                <div className="font-semibold text-foreground">{plan.name}</div>
                                <div className="text-muted-foreground tabular-nums">
                                    ${formatAmount(plan.price)} → ${formatAmount(plan.quota_amount)} · {plan.duration_days}d
                                </div>
                            </div>
                            <div className="flex items-center gap-2">
                                <Switch checked={plan.enabled} onCheckedChange={() => void handleToggleEnabled(plan)} />
                                <button
                                    type="button"
                                    onClick={() => void handleDelete(plan.id)}
                                    className="rounded-lg p-1.5 text-destructive hover:bg-destructive/10"
                                >
                                    <Trash2 className="size-3.5" />
                                </button>
                            </div>
                        </div>
                    ))}
                </div>
            )}

            {plans.length > 0 && (
                <form onSubmit={(e) => void handleGrant(e)} className="flex flex-wrap items-center gap-2 border-t border-border/60 pt-3">
                    <Input
                        type="number"
                        min="1"
                        value={grantUserId}
                        onChange={(e) => setGrantUserId(e.target.value)}
                        placeholder={t('quotaPacks.grantUserId')}
                        className="h-8 w-32 rounded-xl text-xs"
                    />
                    <select
                        value={grantPlanId || String(plans[0]?.id ?? '')}
                        onChange={(e) => setGrantPlanId(e.target.value)}
                        className="h-8 rounded-xl border border-input bg-background px-2 text-xs"
                    >
                        {plans.map((p) => (
                            <option key={p.id} value={p.id}>
                                {p.name}
                            </option>
                        ))}
                    </select>
                    <Button type="submit" size="sm" variant="secondary" className="h-8 rounded-xl text-xs" disabled={grantPack.isPending}>
                        {t('quotaPacks.grantSubmit')}
                    </Button>
                </form>
            )}
        </div>
    );
}

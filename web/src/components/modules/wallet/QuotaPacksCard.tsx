import { useState } from 'react';
import { useTranslations } from 'use-intl';
import { Loader2, Package, ShoppingBag } from 'lucide-react';
import { toast } from 'sonner';
import { useMyQuotaPacks, usePurchaseQuotaPack, useQuotaPackPlans } from '@/api/quota-pack';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { formatAmount, formatDateTime } from '@/lib/format';
import { cn } from '@/lib/utils';

export function QuotaPacksCard() {
    const t = useTranslations('wallet');
    const plansQuery = useQuotaPackPlans();
    const myPacksQuery = useMyQuotaPacks();
    const purchase = usePurchaseQuotaPack();
    const [buyingPlanId, setBuyingPlanId] = useState<number | null>(null);

    const plans = plansQuery.data?.items ?? [];
    const myPacks = myPacksQuery.data?.items ?? [];

    if (plans.length === 0 && myPacks.length === 0) {
        return null;
    }

    const handleBuy = async (planId: number) => {
        setBuyingPlanId(planId);
        try {
            await purchase.mutateAsync(planId);
            toast.success(t('quotaPacks.purchaseSuccess'));
        } catch (err) {
            toast.error(t('quotaPacks.purchaseFailed'), {
                description: err instanceof Error ? err.message : undefined,
            });
        } finally {
            setBuyingPlanId(null);
        }
    };

    return (
        <div className="shrink-0 space-y-4 rounded-3xl border border-border bg-card p-4">
            <div className="flex items-center gap-2">
                <Package className="size-4 text-primary" />
                <h3 className="text-sm font-semibold text-card-foreground">{t('quotaPacks.title')}</h3>
            </div>

            {myPacks.length > 0 && (
                <div className="space-y-2">
                    <div className="text-xs font-medium text-muted-foreground">{t('quotaPacks.myPacks')}</div>
                    <div className="grid grid-cols-1 gap-2.5 md:grid-cols-2">
                        {myPacks.map((pack) => {
                            const remaining = Math.max(0, pack.total_quota - pack.used_quota);
                            const pct = pack.total_quota > 0
                                ? Math.min(100, Math.round((remaining / pack.total_quota) * 100))
                                : 0;
                            return (
                                <div
                                    key={pack.id}
                                    className="space-y-2 rounded-2xl border border-border/70 bg-muted/35 p-3 text-xs"
                                >
                                    <div className="flex items-center justify-between gap-2">
                                        <span className="font-semibold text-foreground">{pack.plan_name}</span>
                                        <Badge
                                            variant="secondary"
                                            className={cn(
                                                'text-[10px]',
                                                pack.status === 'active'
                                                    ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                                                    : 'bg-muted text-muted-foreground',
                                            )}
                                        >
                                            {t(`quotaPacks.status.${pack.status}`)}
                                        </Badge>
                                    </div>
                                    <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                                        <div
                                            className="h-full rounded-full bg-primary transition-all"
                                            style={{ width: `${pct}%` }}
                                        />
                                    </div>
                                    <div className="flex flex-wrap items-center justify-between gap-2 text-muted-foreground tabular-nums">
                                        <span>
                                            {t('quotaPacks.remaining', {
                                                left: formatAmount(remaining),
                                                total: formatAmount(pack.total_quota),
                                            })}
                                        </span>
                                        <span>
                                            {t('quotaPacks.expiresAt', { time: formatDateTime(pack.expires_at, '-') })}
                                        </span>
                                    </div>
                                    {pack.allowed_models && pack.allowed_models.length > 0 && (
                                        <div className="truncate text-[11px] text-muted-foreground">
                                            {t('quotaPacks.models', { models: pack.allowed_models.join(', ') })}
                                        </div>
                                    )}
                                </div>
                            );
                        })}
                    </div>
                </div>
            )}

            {plans.length > 0 && (
                <div className="space-y-2">
                    <div className="text-xs font-medium text-muted-foreground">{t('quotaPacks.availablePlans')}</div>
                    <div className="grid grid-cols-1 gap-2.5 md:grid-cols-3">
                        {plans.map((plan) => (
                            <div
                                key={plan.id}
                                className="flex flex-col justify-between gap-3 rounded-2xl border border-border/70 bg-muted/25 p-3 text-xs"
                            >
                                <div className="space-y-1">
                                    <div className="flex items-center justify-between gap-2">
                                        <span className="font-semibold text-foreground">{plan.name}</span>
                                        <span className="font-semibold text-primary tabular-nums">
                                            ${formatAmount(plan.price)}
                                        </span>
                                    </div>
                                    {plan.description && (
                                        <p className="text-muted-foreground">{plan.description}</p>
                                    )}
                                    <div className="text-muted-foreground tabular-nums">
                                        {t('quotaPacks.planQuota', {
                                            quota: formatAmount(plan.quota_amount),
                                            days: plan.duration_days,
                                        })}
                                    </div>
                                    {plan.daily_limit > 0 && (
                                        <div className="text-muted-foreground tabular-nums">
                                            {t('quotaPacks.dailyLimit', { limit: formatAmount(plan.daily_limit) })}
                                        </div>
                                    )}
                                </div>
                                <Button
                                    type="button"
                                    size="sm"
                                    className="h-8 w-full rounded-xl text-xs"
                                    disabled={buyingPlanId !== null}
                                    onClick={() => void handleBuy(plan.id)}
                                >
                                    {buyingPlanId === plan.id ? (
                                        <Loader2 className="size-3.5 animate-spin" />
                                    ) : (
                                        <ShoppingBag className="size-3.5" />
                                    )}
                                    {t('quotaPacks.buy')}
                                </Button>
                            </div>
                        ))}
                    </div>
                </div>
            )}
        </div>
    );
}

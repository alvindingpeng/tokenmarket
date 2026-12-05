import { useState } from 'react';
import { useTranslations } from 'use-intl';
import { Check, Copy, Gift, Users } from 'lucide-react';
import { toast } from 'sonner';
import { useReferralSummary } from '@/api/referral';
import { Button } from '@/components/ui/button';
import { formatAmount, formatDateTime } from '@/lib/format';

export function ReferralCard() {
    const t = useTranslations('wallet');
    const summary = useReferralSummary();
    const [copied, setCopied] = useState(false);

    if (summary.isLoading || !summary.data) return null;
    const data = summary.data;
    if (!data.enabled && data.invited_count === 0 && data.recent_rewards.length === 0) {
        return null;
    }

    const origin = typeof window !== 'undefined' ? window.location.origin : '';
    const inviteLink = `${origin}/?ref=${data.invite_code}`;

    const handleCopy = async () => {
        try {
            await navigator.clipboard.writeText(inviteLink);
            setCopied(true);
            toast.success(t('referral.copied'));
            window.setTimeout(() => setCopied(false), 1600);
        } catch {
            toast.error(t('referral.copyFailed'));
        }
    };

    return (
        <div className="shrink-0 space-y-3 rounded-3xl border border-border bg-card p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                    <Gift className="size-4 text-primary" />
                    <h3 className="text-sm font-semibold text-card-foreground">{t('referral.title')}</h3>
                </div>
                <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
                    <span className="inline-flex items-center gap-1">
                        <Users className="size-3.5" />
                        {t('referral.invitedCount', { count: data.invited_count })}
                    </span>
                    <span className="font-medium text-emerald-600 dark:text-emerald-400 tabular-nums">
                        {t('referral.totalEarned', { amount: formatAmount(data.total_earned) })}
                    </span>
                </div>
            </div>

            <div className="flex flex-wrap items-center gap-2 rounded-2xl border border-border/60 bg-muted/35 p-2.5">
                <code className="min-w-0 flex-1 truncate font-mono text-xs text-foreground">{inviteLink}</code>
                <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    className="h-8 rounded-xl text-xs"
                    onClick={() => void handleCopy()}
                >
                    {copied ? <Check className="size-3.5 text-emerald-500" /> : <Copy className="size-3.5" />}
                    {copied ? t('referral.copied') : t('referral.copyLink')}
                </Button>
            </div>

            <p className="text-xs text-muted-foreground">
                {t('referral.ruleSummary', {
                    rate: (data.commission_rate * 100).toFixed(0),
                    bonus: formatAmount(data.register_bonus),
                    cap: data.commission_cap > 0 ? formatAmount(data.commission_cap) : t('referral.noCap'),
                })}
            </p>

            {data.recent_rewards.length > 0 && (
                <div className="space-y-1.5 border-t border-border/60 pt-2">
                    <div className="text-xs font-medium text-muted-foreground">{t('referral.recentTitle')}</div>
                    <div className="grid gap-1.5">
                        {data.recent_rewards.slice(0, 5).map((item) => (
                            <div
                                key={item.id}
                                className="flex items-center justify-between gap-2 rounded-xl bg-muted/40 px-3 py-1.5 text-xs"
                            >
                                <span className="text-muted-foreground">
                                    {item.trigger_kind === 'register'
                                        ? t('referral.triggerRegister')
                                        : t('referral.triggerRecharge')}
                                    {' · '}
                                    {formatDateTime(item.created_at, '-')}
                                </span>
                                <span className="font-medium text-emerald-600 dark:text-emerald-400 tabular-nums">
                                    +{formatAmount(item.reward_amount)}
                                </span>
                            </div>
                        ))}
                    </div>
                </div>
            )}
        </div>
    );
}

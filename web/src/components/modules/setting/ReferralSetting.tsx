import { useState } from 'react';
import { useTranslations } from 'use-intl';
import { Gift, Loader2, Save } from 'lucide-react';
import { toast } from 'sonner';
import { SettingKey, useSetSetting, useSettingList } from '@/api/setting';
import { useAdminReferralRewards } from '@/api/referral';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { formatAmount, formatDateTime } from '@/lib/format';

const REFERRAL_KEYS = [
    SettingKey.ReferralEnabled,
    SettingKey.ReferralRegisterBonus,
    SettingKey.ReferralCommissionRate,
    SettingKey.ReferralCommissionCap,
] as const;

export function SettingReferral() {
    const t = useTranslations('setting');
    const settings = useSettingList();
    const setSetting = useSetSetting();
    const rewards = useAdminReferralRewards(10, 0);
    const [draft, setDraft] = useState<Record<string, string>>({});
    const [saving, setSaving] = useState(false);

    const valueOf = (key: string) =>
        draft[key] ?? (settings.data ?? []).find((item) => item.key === key)?.value ?? '';
    const setValue = (key: string, value: string) =>
        setDraft((prev) => ({ ...prev, [key]: value }));

    const enabled = valueOf(SettingKey.ReferralEnabled) === 'true';

    const handleSave = async () => {
        const dirty = REFERRAL_KEYS.filter((key) => draft[key] !== undefined);
        if (dirty.length === 0) {
            toast.info(t('payment.nothingToSave'));
            return;
        }
        setSaving(true);
        try {
            for (const key of dirty) {
                await setSetting.mutateAsync({ key, value: draft[key] });
            }
            setDraft({});
            toast.success(t('referral.saved'));
        } catch (err) {
            toast.error(t('referral.saveFailed'), {
                description: err instanceof Error ? err.message : undefined,
            });
        } finally {
            setSaving(false);
        }
    };

    const items = rewards.data?.items ?? [];

    return (
        <div className="w-full space-y-4 rounded-3xl border border-border bg-card p-6">
            <div className="flex items-center justify-between gap-3">
                <div className="flex items-center gap-2">
                    <Gift className="size-5 text-primary" />
                    <h2 className="text-lg font-bold text-card-foreground">{t('referral.title')}</h2>
                </div>
                <Button size="sm" className="rounded-xl" onClick={() => void handleSave()} disabled={saving}>
                    {saving ? <Loader2 className="size-4 animate-spin" /> : <Save className="size-4" />}
                    {t('referral.save')}
                </Button>
            </div>

            <div className="flex items-center justify-between rounded-2xl border border-border/70 bg-muted/35 px-3 py-2.5">
                <span className="text-sm font-medium">{t('referral.enabled')}</span>
                <Switch
                    checked={enabled}
                    onCheckedChange={(checked) => setValue(SettingKey.ReferralEnabled, checked ? 'true' : 'false')}
                />
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div className="space-y-1.5">
                    <Label className="text-xs">{t('referral.registerBonus')}</Label>
                    <Input
                        type="number"
                        step="0.1"
                        min="0"
                        value={valueOf(SettingKey.ReferralRegisterBonus)}
                        onChange={(e) => setValue(SettingKey.ReferralRegisterBonus, e.target.value)}
                        className="h-9 rounded-xl text-sm"
                    />
                </div>
                <div className="space-y-1.5">
                    <Label className="text-xs">{t('referral.commissionRate')}</Label>
                    <Input
                        type="number"
                        step="0.01"
                        min="0"
                        max="1"
                        value={valueOf(SettingKey.ReferralCommissionRate)}
                        onChange={(e) => setValue(SettingKey.ReferralCommissionRate, e.target.value)}
                        className="h-9 rounded-xl text-sm"
                    />
                </div>
                <div className="space-y-1.5">
                    <Label className="text-xs">{t('referral.commissionCap')}</Label>
                    <Input
                        type="number"
                        step="1"
                        min="0"
                        value={valueOf(SettingKey.ReferralCommissionCap)}
                        onChange={(e) => setValue(SettingKey.ReferralCommissionCap, e.target.value)}
                        className="h-9 rounded-xl text-sm"
                    />
                </div>
            </div>

            {items.length > 0 && (
                <div className="space-y-2 border-t border-border/60 pt-3">
                    <div className="text-xs font-medium text-muted-foreground">{t('referral.recentRewards')}</div>
                    <div className="space-y-1.5">
                        {items.map((row) => (
                            <div
                                key={row.id}
                                className="flex items-center justify-between gap-2 rounded-xl bg-muted/40 px-3 py-1.5 text-xs"
                            >
                                <span className="truncate text-muted-foreground">
                                    {row.inviter_name || `#${row.inviter_id}`} → {row.invitee_name || `#${row.invitee_id}`}
                                    {' · '}
                                    {row.trigger_kind}
                                    {' · '}
                                    {formatDateTime(row.created_at, '-')}
                                </span>
                                <span className="shrink-0 font-medium text-emerald-600 dark:text-emerald-400 tabular-nums">
                                    +${formatAmount(row.reward_amount)}
                                </span>
                            </div>
                        ))}
                    </div>
                </div>
            )}
        </div>
    );
}

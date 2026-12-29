import { useEffect, useState } from 'react';
import { useTranslations } from 'use-intl';
import { Building2, FileSpreadsheet, FileText, Loader2, RefreshCw } from 'lucide-react';
import { toast } from 'sonner';
import {
    monthlyInvoiceUrl,
    updateAutoRecharge,
    updateBillingProfile,
    useAutoRecharge,
    useBillingProfile,
} from '@/api/wallet';
import { useOrgList } from '@/api/org';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { formatAmount } from '@/lib/format';

function currentMonthValue() {
    const now = new Date();
    return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`;
}

export function EnterpriseBillingCard() {
    const t = useTranslations('wallet');
    const arQuery = useAutoRecharge();
    const orgsQuery = useOrgList();
    const [enabled, setEnabled] = useState(false);
    const [threshold, setThreshold] = useState('5');
    const [amount, setAmount] = useState('20');
    const [saving, setSaving] = useState(false);
    const [month, setMonth] = useState(currentMonthValue);
    const [orgId, setOrgId] = useState(0);

    const profileQuery = useBillingProfile(orgId);
    const [invoiceTitle, setInvoiceTitle] = useState('');
    const [invoiceTaxID, setInvoiceTaxID] = useState('');
    const [invoiceAddress, setInvoiceAddress] = useState('');
    const [billingEmail, setBillingEmail] = useState('');
    const [savingProfile, setSavingProfile] = useState(false);

    useEffect(() => {
        if (arQuery.data) {
            setEnabled(arQuery.data.enabled);
            setThreshold(String(arQuery.data.threshold || 5));
            setAmount(String(arQuery.data.amount || 20));
        }
    }, [arQuery.data]);

    useEffect(() => {
        if (profileQuery.data) {
            setInvoiceTitle(profileQuery.data.invoice_title || '');
            setInvoiceTaxID(profileQuery.data.invoice_tax_id || '');
            setInvoiceAddress(profileQuery.data.invoice_address || '');
            setBillingEmail(profileQuery.data.billing_email || '');
        }
    }, [profileQuery.data]);

    const handleSave = async () => {
        setSaving(true);
        try {
            await updateAutoRecharge({
                enabled,
                threshold: parseFloat(threshold) || 0,
                amount: parseFloat(amount) || 0,
            });
            toast.success(t('enterprise.saved'));
            void arQuery.refetch();
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('enterprise.saveFailed'));
        } finally {
            setSaving(false);
        }
    };

    const handleSaveProfile = async () => {
        setSavingProfile(true);
        try {
            await updateBillingProfile({
                org_id: orgId,
                invoice_title: invoiceTitle.trim(),
                invoice_tax_id: invoiceTaxID.trim(),
                invoice_address: invoiceAddress.trim(),
                billing_email: billingEmail.trim(),
            });
            toast.success(t('enterprise.profileSaved'));
            void profileQuery.refetch();
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('enterprise.saveFailed'));
        } finally {
            setSavingProfile(false);
        }
    };

    const creditLimit = arQuery.data?.credit_limit ?? 0;
    const orgs = orgsQuery.data ?? [];

    return (
        <div className="space-y-4 rounded-3xl border border-border bg-card p-5">
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                <div className="space-y-3">
                    <div className="flex items-center justify-between">
                        <div className="flex items-center gap-2">
                            <RefreshCw className="size-4 text-primary" />
                            <h3 className="text-sm font-semibold">{t('enterprise.autoRechargeTitle')}</h3>
                        </div>
                        {creditLimit > 0 && (
                            <Badge variant="secondary" className="text-[11px]">
                                {t('enterprise.creditLimit', { amount: formatAmount(creditLimit) })}
                            </Badge>
                        )}
                    </div>
                    <label className="flex items-center justify-between text-xs">
                        <span>{t('enterprise.autoRechargeEnable')}</span>
                        <Switch checked={enabled} onCheckedChange={setEnabled} />
                    </label>
                    <div className="grid grid-cols-2 gap-2">
                        <div className="space-y-1">
                            <Label className="text-xs">{t('enterprise.threshold')}</Label>
                            <Input type="number" min="0" step="0.01" value={threshold} onChange={(e) => setThreshold(e.target.value)} className="h-8 rounded-xl text-xs" />
                        </div>
                        <div className="space-y-1">
                            <Label className="text-xs">{t('enterprise.amount')}</Label>
                            <Input type="number" min="0" step="0.01" value={amount} onChange={(e) => setAmount(e.target.value)} className="h-8 rounded-xl text-xs" />
                        </div>
                    </div>
                    <Button size="sm" className="h-8 rounded-xl text-xs" onClick={() => void handleSave()} disabled={saving}>
                        {saving && <Loader2 className="size-3.5 animate-spin" />}
                        {t('enterprise.saveBtn')}
                    </Button>
                </div>

                <div className="space-y-3 border-t border-border/60 pt-4 md:border-l md:border-t-0 md:pl-5 md:pt-0">
                    <div className="flex items-center gap-2">
                        <FileText className="size-4 text-primary" />
                        <h3 className="text-sm font-semibold">{t('enterprise.invoiceTitle')}</h3>
                    </div>
                    <p className="text-xs text-muted-foreground">{t('enterprise.invoiceDesc')}</p>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                        <div className="space-y-1">
                            <Label className="text-xs">{t('enterprise.month')}</Label>
                            <Input type="month" value={month} onChange={(e) => setMonth(e.target.value)} className="h-8 rounded-xl text-xs" />
                        </div>
                        {orgs.length > 0 && (
                            <div className="space-y-1">
                                <Label className="text-xs">{t('enterprise.account')}</Label>
                                <select
                                    className="h-8 w-full rounded-xl border border-input bg-background px-2 text-xs"
                                    value={orgId}
                                    onChange={(e) => setOrgId(Number(e.target.value))}
                                >
                                    <option value={0}>{t('enterprise.personal')}</option>
                                    {orgs.map((o) => (
                                        <option key={o.id} value={o.id}>{o.name}</option>
                                    ))}
                                </select>
                            </div>
                        )}
                    </div>
                    <div className="flex flex-wrap gap-2">
                        <Button
                            size="sm"
                            variant="outline"
                            className="h-8 rounded-xl text-xs"
                            onClick={() => window.open(monthlyInvoiceUrl(month, 'html', orgId), '_blank', 'noopener')}
                        >
                            <FileText className="size-3.5" />
                            {t('enterprise.printInvoice')}
                        </Button>
                        <Button
                            size="sm"
                            variant="outline"
                            className="h-8 rounded-xl text-xs"
                            onClick={() => {
                                window.location.href = monthlyInvoiceUrl(month, 'csv', orgId);
                            }}
                        >
                            <FileSpreadsheet className="size-3.5" />
                            {t('enterprise.exportCsv')}
                        </Button>
                    </div>
                </div>
            </div>

            <div className="space-y-3 border-t border-border/60 pt-4">
                <div className="flex items-center gap-2">
                    <Building2 className="size-4 text-primary" />
                    <h3 className="text-sm font-semibold">{t('enterprise.profileTitle')}</h3>
                </div>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
                    <div className="space-y-1">
                        <Label className="text-xs">{t('enterprise.invoiceEntity')}</Label>
                        <Input value={invoiceTitle} onChange={(e) => setInvoiceTitle(e.target.value)} className="h-8 rounded-xl text-xs" />
                    </div>
                    <div className="space-y-1">
                        <Label className="text-xs">{t('enterprise.taxId')}</Label>
                        <Input value={invoiceTaxID} onChange={(e) => setInvoiceTaxID(e.target.value)} className="h-8 rounded-xl text-xs" />
                    </div>
                    <div className="space-y-1">
                        <Label className="text-xs">{t('enterprise.billingEmail')}</Label>
                        <Input type="email" value={billingEmail} onChange={(e) => setBillingEmail(e.target.value)} className="h-8 rounded-xl text-xs" />
                    </div>
                    <div className="space-y-1">
                        <Label className="text-xs">{t('enterprise.invoiceAddress')}</Label>
                        <Input value={invoiceAddress} onChange={(e) => setInvoiceAddress(e.target.value)} className="h-8 rounded-xl text-xs" />
                    </div>
                </div>
                <Button size="sm" variant="secondary" className="h-8 rounded-xl text-xs" onClick={() => void handleSaveProfile()} disabled={savingProfile}>
                    {savingProfile && <Loader2 className="size-3.5 animate-spin" />}
                    {t('enterprise.saveProfileBtn')}
                </Button>
            </div>
        </div>
    );
}

import { useState } from 'react';
import { useTranslations } from 'use-intl';
import { ArrowRightLeft, Building2, Loader2, Plus, Trash2, UserPlus, Users } from 'lucide-react';
import { toast } from 'sonner';
import {
    useAddOrgMember,
    useCreateOrg,
    useOrgList,
    useOrgMembers,
    useRemoveOrgMember,
    useTransferToOrg,
    type OrgRole,
} from '@/api/org';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Badge } from '@/components/ui/badge';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { formatAmount } from '@/lib/format';

const ORG_ROLES: OrgRole[] = ['owner', 'admin', 'developer', 'billing', 'viewer'];

export function OrgPanel() {
    const t = useTranslations('org');
    const orgsQuery = useOrgList();
    const createOrg = useCreateOrg();
    const addMember = useAddOrgMember();
    const removeMember = useRemoveOrgMember();
    const transfer = useTransferToOrg();

    const [selectedOrgId, setSelectedOrgId] = useState<number | null>(null);
    const [newName, setNewName] = useState('');
    const [newDesc, setNewDesc] = useState('');
    const [newDomains, setNewDomains] = useState('');
    const [memberIdent, setMemberIdent] = useState('');
    const [memberRole, setMemberRole] = useState<OrgRole>('developer');
    const [transferAmount, setTransferAmount] = useState('');

    const orgs = orgsQuery.data ?? [];
    const activeOrg = orgs.find((o) => o.id === selectedOrgId) ?? orgs[0] ?? null;
    const membersQuery = useOrgMembers(activeOrg?.id ?? null);
    const members = membersQuery.data ?? [];

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!newName.trim()) return;
        try {
            const created = await createOrg.mutateAsync({
                name: newName.trim(),
                description: newDesc.trim() || undefined,
                sso_email_domains: newDomains
                    .split(',')
                    .map((s) => s.trim())
                    .filter(Boolean),
            });
            setNewName('');
            setNewDesc('');
            setNewDomains('');
            setSelectedOrgId(created.id);
            toast.success(t('created'));
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('error'));
        }
    };

    const handleAddMember = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!activeOrg || !memberIdent.trim()) return;
        try {
            await addMember.mutateAsync({
                orgId: activeOrg.id,
                identifier: memberIdent.trim(),
                role: memberRole,
            });
            setMemberIdent('');
            toast.success(t('memberAdded'));
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('error'));
        }
    };

    const handleTransfer = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!activeOrg) return;
        const amt = parseFloat(transferAmount);
        if (!amt || amt <= 0) return;
        try {
            await transfer.mutateAsync({ orgId: activeOrg.id, amount: amt });
            setTransferAmount('');
            toast.success(t('transferred'));
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('error'));
        }
    };

    return (
        <section className="w-full space-y-5 rounded-3xl border border-border bg-card p-6">
            <div className="flex items-center gap-2">
                <Building2 className="size-5 text-primary" />
                <div>
                    <h2 className="text-lg font-bold text-card-foreground">{t('title')}</h2>
                    <p className="text-xs text-muted-foreground">{t('description')}</p>
                </div>
            </div>

            <form onSubmit={(e) => void handleCreate(e)} className="grid grid-cols-1 gap-2.5 rounded-2xl border border-border/60 bg-muted/25 p-3 sm:grid-cols-3">
                <div className="space-y-1">
                    <Label className="text-xs">{t('name')}</Label>
                    <Input value={newName} onChange={(e) => setNewName(e.target.value)} placeholder={t('namePlaceholder')} className="h-8 rounded-xl text-xs" required />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('descLabel')}</Label>
                    <Input value={newDesc} onChange={(e) => setNewDesc(e.target.value)} placeholder={t('descPlaceholder')} className="h-8 rounded-xl text-xs" />
                </div>
                <div className="space-y-1">
                    <Label className="text-xs">{t('ssoDomains')}</Label>
                    <Input value={newDomains} onChange={(e) => setNewDomains(e.target.value)} placeholder="company.com" className="h-8 rounded-xl text-xs" />
                </div>
                <div className="sm:col-span-3">
                    <Button type="submit" size="sm" className="h-8 rounded-xl text-xs" disabled={createOrg.isPending}>
                        {createOrg.isPending ? <Loader2 className="size-3.5 animate-spin" /> : <Plus className="size-3.5" />}
                        {t('create')}
                    </Button>
                </div>
            </form>

            {orgs.length === 0 ? (
                <p className="text-xs text-muted-foreground">{t('empty')}</p>
            ) : (
                <div className="space-y-4">
                    <div className="flex flex-wrap gap-2">
                        {orgs.map((org) => (
                            <button
                                key={org.id}
                                type="button"
                                onClick={() => setSelectedOrgId(org.id)}
                                className={`flex items-center gap-2 rounded-xl border px-3 py-1.5 text-xs font-medium transition-colors ${
                                    activeOrg?.id === org.id
                                        ? 'border-primary bg-primary/10 text-primary'
                                        : 'border-border bg-background text-muted-foreground hover:text-foreground'
                                }`}
                            >
                                <Building2 className="size-3.5" />
                                {org.name}
                                {org.my_role && <Badge variant="secondary" className="text-[10px]">{org.my_role}</Badge>}
                            </button>
                        ))}
                    </div>

                    {activeOrg && (
                        <div className="space-y-4 rounded-2xl border border-border/70 p-4">
                            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                                <div className="rounded-xl bg-muted/40 p-2.5">
                                    <div className="text-[11px] text-muted-foreground">{t('balance')}</div>
                                    <div className="text-sm font-semibold">${formatAmount(activeOrg.balance)}</div>
                                </div>
                                <div className="rounded-xl bg-muted/40 p-2.5">
                                    <div className="text-[11px] text-muted-foreground">{t('creditLimit')}</div>
                                    <div className="text-sm font-semibold">${formatAmount(activeOrg.credit_limit)}</div>
                                </div>
                                <div className="rounded-xl bg-muted/40 p-2.5">
                                    <div className="text-[11px] text-muted-foreground">{t('monthSpent')}</div>
                                    <div className="text-sm font-semibold">${formatAmount(activeOrg.month_spent ?? 0)}</div>
                                </div>
                                <div className="rounded-xl bg-muted/40 p-2.5">
                                    <div className="text-[11px] text-muted-foreground">{t('membersKeys')}</div>
                                    <div className="text-sm font-semibold">{activeOrg.member_count ?? 0} / {activeOrg.api_key_count ?? 0}</div>
                                </div>
                            </div>

                            <form onSubmit={(e) => void handleTransfer(e)} className="flex flex-wrap items-end gap-2">
                                <div className="space-y-1">
                                    <Label className="text-xs">{t('transferLabel')}</Label>
                                    <Input
                                        type="number"
                                        step="0.01"
                                        min="0.01"
                                        value={transferAmount}
                                        onChange={(e) => setTransferAmount(e.target.value)}
                                        placeholder="10.00"
                                        className="h-8 w-36 rounded-xl text-xs"
                                    />
                                </div>
                                <Button type="submit" size="sm" variant="outline" className="h-8 rounded-xl text-xs" disabled={transfer.isPending}>
                                    <ArrowRightLeft className="size-3.5" />
                                    {t('transferBtn')}
                                </Button>
                            </form>

                            <div className="space-y-2 border-t border-border/60 pt-3">
                                <div className="flex items-center gap-1.5 text-xs font-medium">
                                    <Users className="size-3.5" />
                                    {t('membersTitle')}
                                </div>
                                <form onSubmit={(e) => void handleAddMember(e)} className="flex flex-wrap items-center gap-2">
                                    <Input
                                        value={memberIdent}
                                        onChange={(e) => setMemberIdent(e.target.value)}
                                        placeholder={t('memberPlaceholder')}
                                        className="h-8 w-48 rounded-xl text-xs"
                                    />
                                    <Select value={memberRole} onValueChange={(v) => setMemberRole(v as OrgRole)}>
                                        <SelectTrigger className="h-8 w-32 rounded-xl text-xs">
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent>
                                            {ORG_ROLES.map((r) => (
                                                <SelectItem key={r} value={r} className="text-xs">{r}</SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                    <Button type="submit" size="sm" className="h-8 rounded-xl text-xs" disabled={addMember.isPending}>
                                        <UserPlus className="size-3.5" />
                                        {t('addMember')}
                                    </Button>
                                </form>

                                <div className="space-y-1.5 pt-1">
                                    {members.map((m) => (
                                        <div key={m.id} className="flex items-center justify-between rounded-xl border border-border/60 px-3 py-1.5 text-xs">
                                            <div className="flex items-center gap-2">
                                                <span className="font-medium">{m.username}</span>
                                                {m.email && <span className="text-muted-foreground">{m.email}</span>}
                                            </div>
                                            <div className="flex items-center gap-2">
                                                <Badge variant="outline" className="text-[10px]">{m.role}</Badge>
                                                <button
                                                    type="button"
                                                    onClick={() => removeMember.mutate({ orgId: activeOrg.id, userId: m.user_id })}
                                                    className="text-muted-foreground hover:text-destructive"
                                                    aria-label={t('removeMember')}
                                                >
                                                    <Trash2 className="size-3.5" />
                                                </button>
                                            </div>
                                        </div>
                                    ))}
                                </div>
                            </div>
                        </div>
                    )}
                </div>
            )}
        </section>
    );
}

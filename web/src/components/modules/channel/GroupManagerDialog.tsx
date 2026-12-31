import { useMemo, useState } from 'react';
import { useTranslations } from 'use-intl';
import { Check, Loader2, Pencil, Plus, Search, Trash2, X } from 'lucide-react';
import { toast } from 'sonner';
import {
    useChannelGroups,
    useCreateChannelGroup,
    useDeleteChannelGroup,
    useSetChannelGroupMembers,
    useUpdateChannelGroup,
    type ChannelGroup,
    type ChannelGroupPolicy,
} from '@/api/channel-group';
import type { ChannelStatsFormatted } from '@/api/channel';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { CHANNEL_GROUP_COLOR_PRESETS, toggleGroupID } from './groupFilter';
import { cn } from '@/lib/utils';

type DraftState = {
    id: number | null;
    name: string;
    color: string;
    description: string;
    sort_order: number;
    default_max_concurrency: string;
    default_fill_price: '' | 'on' | 'min' | 'off';
    default_model_auto_add: boolean;
    channel_ids: number[];
};

const EMPTY_DRAFT: DraftState = {
    id: null,
    name: '',
    color: CHANNEL_GROUP_COLOR_PRESETS[0],
    description: '',
    sort_order: 0,
    default_max_concurrency: '',
    default_fill_price: '',
    default_model_auto_add: false,
    channel_ids: [],
};

const FOLLOW = '__follow__';

function toDraft(group: ChannelGroup): DraftState {
    return {
        id: group.id,
        name: group.name,
        color: group.color || CHANNEL_GROUP_COLOR_PRESETS[0],
        description: group.description || '',
        sort_order: group.sort_order || 0,
        default_max_concurrency:
            group.policy?.default_max_concurrency && group.policy.default_max_concurrency > 0
                ? String(group.policy.default_max_concurrency)
                : '',
        default_fill_price: group.policy?.default_fill_price ?? '',
        default_model_auto_add: Boolean(group.policy?.default_model_auto_add),
        channel_ids: [...(group.channel_ids ?? [])],
    };
}

export function GroupManagerDialog({
    open,
    onOpenChange,
    channels,
}: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    channels: ChannelStatsFormatted[];
}) {
    const t = useTranslations('channel.groups');
    const { data: groups = [], isLoading } = useChannelGroups(open);
    const createGroup = useCreateChannelGroup();
    const updateGroup = useUpdateChannelGroup();
    const deleteGroup = useDeleteChannelGroup();
    const setMembers = useSetChannelGroupMembers();

    const [draft, setDraft] = useState<DraftState | null>(null);
    const [channelSearch, setChannelSearch] = useState('');

    const filteredChannels = useMemo(() => {
        const kw = channelSearch.trim().toLowerCase();
        const sorted = [...channels].sort((a, b) => a.channel_name.localeCompare(b.channel_name));
        if (!kw) return sorted;
        return sorted.filter(
            (ch) =>
                ch.channel_name.toLowerCase().includes(kw) ||
                String(ch.channel_id).includes(kw) ||
                (ch.share_code && ch.share_code.toLowerCase().includes(kw))
        );
    }, [channels, channelSearch]);

    const saving =
        createGroup.isPending || updateGroup.isPending || setMembers.isPending || deleteGroup.isPending;

    const handleSave = async () => {
        if (!draft) return;
        const name = draft.name.trim();
        if (!name) {
            toast.error(t('nameRequired'));
            return;
        }
        const parsedConc = Number.parseInt(draft.default_max_concurrency, 10);
        const policy: ChannelGroupPolicy = {
            default_max_concurrency: Number.isFinite(parsedConc) && parsedConc > 0 ? parsedConc : 0,
            default_fill_price: draft.default_fill_price,
            default_model_auto_add: draft.default_model_auto_add,
        };
        try {
            if (draft.id === null) {
                await createGroup.mutateAsync({
                    name,
                    color: draft.color,
                    description: draft.description.trim(),
                    sort_order: draft.sort_order,
                    policy,
                    channel_ids: draft.channel_ids,
                });
                toast.success(t('created'));
            } else {
                await updateGroup.mutateAsync({
                    id: draft.id,
                    name,
                    color: draft.color,
                    description: draft.description.trim(),
                    sort_order: draft.sort_order,
                    policy,
                });
                await setMembers.mutateAsync({
                    id: draft.id,
                    channel_ids: draft.channel_ids,
                });
                toast.success(t('updated'));
            }
            setDraft(null);
            setChannelSearch('');
        } catch (err) {
            toast.error(err instanceof Error ? err.message : String(err));
        }
    };

    const handleDelete = async (group: ChannelGroup) => {
        try {
            await deleteGroup.mutateAsync(group.id);
            toast.success(t('deleted'));
            if (draft?.id === group.id) setDraft(null);
        } catch (err) {
            toast.error(err instanceof Error ? err.message : String(err));
        }
    };

    const closeDialog = () => {
        setDraft(null);
        setChannelSearch('');
        onOpenChange(false);
    };

    if (!open) return null;

    return (
        <div
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs"
            role="dialog"
            aria-modal="true"
            aria-label={t('managerTitle')}
            onClick={closeDialog}
        >
            <div
                className="w-full max-w-2xl max-h-[85dvh] overflow-y-auto rounded-3xl border border-border bg-card p-6 text-card-foreground shadow-xl space-y-4"
                onClick={(e) => e.stopPropagation()}
            >
                <div className="flex items-center justify-between gap-2">
                    <h2 className="text-lg font-semibold leading-none">{t('managerTitle')}</h2>
                    <Button type="button" variant="ghost" size="icon" className="size-8 rounded-full" onClick={closeDialog} aria-label={t('cancel')}>
                        <X className="size-4" />
                    </Button>
                </div>

                {draft ? (
                    <div className="space-y-4">
                        <div className="grid gap-3 sm:grid-cols-2">
                            <div className="space-y-1.5">
                                <Label htmlFor="cg-name">{t('name')}</Label>
                                <Input
                                    id="cg-name"
                                    value={draft.name}
                                    onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                                    placeholder={t('namePlaceholder')}
                                    className="rounded-xl"
                                />
                            </div>
                            <div className="space-y-1.5">
                                <Label>{t('color')}</Label>
                                <div className="flex h-9 items-center gap-2">
                                    {CHANNEL_GROUP_COLOR_PRESETS.map((hex) => (
                                        <button
                                            key={hex}
                                            type="button"
                                            aria-label={hex}
                                            onClick={() => setDraft({ ...draft, color: hex })}
                                            className={cn(
                                                'size-6 rounded-full transition-transform flex items-center justify-center',
                                                draft.color === hex && 'ring-2 ring-offset-2 ring-foreground scale-110'
                                            )}
                                            style={{ backgroundColor: hex }}
                                        >
                                            {draft.color === hex && <Check className="size-3.5 text-white" />}
                                        </button>
                                    ))}
                                </div>
                            </div>
                        </div>

                        <div className="space-y-1.5">
                            <Label htmlFor="cg-desc">{t('description')}</Label>
                            <Input
                                id="cg-desc"
                                value={draft.description}
                                onChange={(e) => setDraft({ ...draft, description: e.target.value })}
                                placeholder={t('descriptionPlaceholder')}
                                className="rounded-xl"
                            />
                        </div>

                        <div className="grid gap-3 rounded-2xl border border-border/70 bg-muted/30 p-3 sm:grid-cols-3">
                            <div className="space-y-1">
                                <Label htmlFor="cg-conc" className="text-xs">{t('defaultConcurrency')}</Label>
                                <Input
                                    id="cg-conc"
                                    type="number"
                                    min={0}
                                    value={draft.default_max_concurrency}
                                    onChange={(e) => setDraft({ ...draft, default_max_concurrency: e.target.value })}
                                    placeholder="0"
                                    className="h-8 rounded-lg text-xs"
                                />
                            </div>
                            <div className="space-y-1">
                                <Label className="text-xs">{t('defaultFillPrice')}</Label>
                                <Select
                                    value={draft.default_fill_price === '' ? FOLLOW : draft.default_fill_price}
                                    onValueChange={(val) =>
                                        setDraft({
                                            ...draft,
                                            default_fill_price: val === FOLLOW ? '' : (val as 'on' | 'min' | 'off'),
                                        })
                                    }
                                >
                                    <SelectTrigger className="h-8 rounded-lg text-xs">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value={FOLLOW}>{t('fillFollow')}</SelectItem>
                                        <SelectItem value="min">{t('fillMin')}</SelectItem>
                                        <SelectItem value="on">{t('fillReference')}</SelectItem>
                                        <SelectItem value="off">{t('fillOff')}</SelectItem>
                                    </SelectContent>
                                </Select>
                            </div>
                            <div className="flex items-end justify-between gap-2 pb-1">
                                <Label className="text-xs">{t('defaultAutoAdd')}</Label>
                                <Switch
                                    checked={draft.default_model_auto_add}
                                    onCheckedChange={(checked) => setDraft({ ...draft, default_model_auto_add: checked })}
                                />
                            </div>
                        </div>

                        <div className="space-y-2">
                            <div className="flex items-center justify-between gap-2">
                                <Label>{t('membersCount', { count: draft.channel_ids.length })}</Label>
                                <div className="relative w-52">
                                    <Search className="pointer-events-none absolute left-2.5 top-2 size-3.5 text-muted-foreground" />
                                    <Input
                                        value={channelSearch}
                                        onChange={(e) => setChannelSearch(e.target.value)}
                                        placeholder={t('searchChannel')}
                                        className="h-8 rounded-lg pl-8 text-xs"
                                    />
                                </div>
                            </div>
                            <div className="max-h-52 overflow-y-auto rounded-2xl border border-border/70 p-2 grid gap-1 sm:grid-cols-2">
                                {filteredChannels.map((ch) => {
                                    const checked = draft.channel_ids.includes(ch.channel_id);
                                    return (
                                        <button
                                            key={ch.channel_id}
                                            type="button"
                                            onClick={() =>
                                                setDraft({
                                                    ...draft,
                                                    channel_ids: toggleGroupID(draft.channel_ids, ch.channel_id),
                                                })
                                            }
                                            className={cn(
                                                'flex items-center gap-2 rounded-xl border px-2.5 py-1.5 text-left text-xs transition-colors',
                                                checked
                                                    ? 'border-primary/50 bg-primary/10 text-foreground font-medium'
                                                    : 'border-transparent hover:bg-muted/60 text-muted-foreground'
                                            )}
                                        >
                                            <span
                                                className={cn(
                                                    'flex size-4 shrink-0 items-center justify-center rounded border',
                                                    checked ? 'border-primary bg-primary text-primary-foreground' : 'border-border'
                                                )}
                                            >
                                                {checked && <Check className="size-3" />}
                                            </span>
                                            <span className="truncate">{ch.channel_name}</span>
                                            {ch.share_code && (
                                                <span className="ml-auto shrink-0 text-[10px] opacity-70">#{ch.share_code}</span>
                                            )}
                                        </button>
                                    );
                                })}
                                {filteredChannels.length === 0 && (
                                    <p className="col-span-full py-4 text-center text-xs text-muted-foreground">
                                        {t('emptyChannels')}
                                    </p>
                                )}
                            </div>
                        </div>

                        <div className="flex justify-end gap-2 pt-2">
                            <Button
                                type="button"
                                variant="outline"
                                className="rounded-xl"
                                onClick={() => setDraft(null)}
                                disabled={saving}
                            >
                                <X className="size-4" />
                                {t('cancel')}
                            </Button>
                            <Button type="button" className="rounded-xl" onClick={() => void handleSave()} disabled={saving}>
                                {saving && <Loader2 className="size-4 animate-spin" />}
                                {t('save')}
                            </Button>
                        </div>
                    </div>
                ) : (
                    <div className="space-y-3">
                        <div className="flex items-center justify-between gap-2">
                            <p className="text-xs text-muted-foreground">{t('managerHint')}</p>
                            <Button
                                type="button"
                                size="sm"
                                className="rounded-xl shrink-0"
                                onClick={() => setDraft({ ...EMPTY_DRAFT })}
                            >
                                <Plus className="size-4" />
                                {t('create')}
                            </Button>
                        </div>
                        {isLoading ? (
                            <div className="flex items-center justify-center py-8 text-muted-foreground">
                                <Loader2 className="size-5 animate-spin" />
                            </div>
                        ) : groups.length === 0 ? (
                            <div className="rounded-2xl border border-dashed border-border py-8 text-center text-xs text-muted-foreground">
                                {t('emptyGroups')}
                            </div>
                        ) : (
                            <div className="space-y-2">
                                {groups.map((group) => (
                                    <div
                                        key={group.id}
                                        className="flex items-center gap-3 rounded-2xl border border-border/70 bg-background/80 p-3"
                                    >
                                        <span
                                            className="size-3 shrink-0 rounded-full"
                                            style={{ backgroundColor: group.color || '#3b82f6' }}
                                        />
                                        <div className="min-w-0 flex-1">
                                            <div className="flex items-center gap-2">
                                                <span className="font-medium text-sm truncate">{group.name}</span>
                                                <span className="rounded-full bg-muted px-2 py-0.5 text-[11px] text-muted-foreground tabular-nums">
                                                    {t('channelCountBadge', { count: group.channel_count })}
                                                </span>
                                                {group.policy?.default_fill_price === 'min' && (
                                                    <span className="rounded-full bg-emerald-500/10 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-400">
                                                        {t('fillMin')}
                                                    </span>
                                                )}
                                            </div>
                                            {group.description && (
                                                <p className="text-xs text-muted-foreground truncate mt-0.5">
                                                    {group.description}
                                                </p>
                                            )}
                                        </div>
                                        <div className="flex items-center gap-1 shrink-0">
                                            <Button
                                                type="button"
                                                variant="ghost"
                                                size="icon"
                                                className="size-8 rounded-lg"
                                                onClick={() => setDraft(toDraft(group))}
                                                aria-label={t('edit')}
                                            >
                                                <Pencil className="size-3.5" />
                                            </Button>
                                            <Button
                                                type="button"
                                                variant="ghost"
                                                size="icon"
                                                className="size-8 rounded-lg text-destructive hover:text-destructive"
                                                onClick={() => void handleDelete(group)}
                                                disabled={saving}
                                                aria-label={t('delete')}
                                            >
                                                <Trash2 className="size-3.5" />
                                            </Button>
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                    </div>
                )}
            </div>
        </div>
    );
}

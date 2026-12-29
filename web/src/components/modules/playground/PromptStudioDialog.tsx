import { useEffect, useState } from 'react';
import { useTranslations } from 'use-intl';
import { BookText, Check, Copy, Loader2, Plus, Trash2, X } from 'lucide-react';
import { toast } from 'sonner';
import {
    useCreatePromptTemplate,
    useDeletePromptTemplate,
    usePromptTemplates,
    useUpdatePromptTemplate,
    type PromptTemplate,
} from '@/api/prompts';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface PromptStudioDialogProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    activeModel?: string;
    onApply: (tpl: PromptTemplate, vars: Record<string, string>) => void;
}

export function PromptStudioDialog({ open, onOpenChange, activeModel, onApply }: PromptStudioDialogProps) {
    const t = useTranslations('playground');
    const { data: prompts = [], isLoading } = usePromptTemplates();
    const createMut = useCreatePromptTemplate();
    const updateMut = useUpdatePromptTemplate();
    const deleteMut = useDeletePromptTemplate();

    const [editingId, setEditingId] = useState<number | null>(null);
    const [slug, setSlug] = useState('');
    const [name, setName] = useState('');
    const [systemPrompt, setSystemPrompt] = useState('');
    const [userTemplate, setUserTemplate] = useState('');
    const [defaultModel, setDefaultModel] = useState('');
    const [varValues, setVarValues] = useState<Record<string, string>>({});
    const [copiedSlug, setCopiedSlug] = useState<string | null>(null);

    const resetForm = () => {
        setEditingId(null);
        setSlug('');
        setName('');
        setSystemPrompt('');
        setUserTemplate('');
        setDefaultModel(activeModel || '');
    };

    const startEdit = (tpl: PromptTemplate) => {
        setEditingId(tpl.id);
        setSlug(tpl.slug);
        setName(tpl.name);
        setSystemPrompt(tpl.system_prompt);
        setUserTemplate(tpl.user_template);
        setDefaultModel(tpl.default_model);
    };

    const handleSave = async () => {
        if (!slug.trim() || !name.trim()) {
            toast.error(t('prompts.missingFields'));
            return;
        }
        try {
            const input = {
                slug: slug.trim().toLowerCase(),
                name: name.trim(),
                system_prompt: systemPrompt,
                user_template: userTemplate,
                default_model: defaultModel.trim(),
            };
            if (editingId) {
                await updateMut.mutateAsync({ id: editingId, input });
            } else {
                await createMut.mutateAsync(input);
            }
            toast.success(t('prompts.saved'));
            resetForm();
        } catch (err) {
            toast.error(err instanceof Error ? err.message : t('prompts.saveFailed'));
        }
    };

    const handleCopyCurl = async (tpl: PromptTemplate) => {
        const origin = typeof window !== 'undefined' ? window.location.origin : 'https://your-gateway.example';
        const varsObj: Record<string, string> = {};
        for (const v of tpl.variables ?? []) {
            varsObj[v] = varValues[v] || `<${v}>`;
        }
        const payload = JSON.stringify(
            {
                prompt_id: tpl.slug,
                ...(Object.keys(varsObj).length > 0 ? { prompt_variables: varsObj } : {}),
                messages: [{ role: 'user', content: 'Hello' }],
            },
            null,
            2,
        );
        const cmd = `curl ${origin}/v1/chat/completions \\\n  -H "Authorization: Bearer <YOUR_API_KEY>" \\\n  -H "Content-Type: application/json" \\\n  -d '${payload}'`;
        try {
            await navigator.clipboard.writeText(cmd);
            setCopiedSlug(tpl.slug);
            toast.success(t('prompts.copiedCurl'));
            setTimeout(() => setCopiedSlug(null), 1500);
        } catch {
            toast.error(t('prompts.saveFailed'));
        }
    };

    const saving = createMut.isPending || updateMut.isPending;

    useEffect(() => {
        if (!open) return;
        const onKey = (e: KeyboardEvent) => {
            if (e.key === 'Escape') onOpenChange(false);
        };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [open, onOpenChange]);

    if (!open) return null;

    return (
        <div
            role="dialog"
            aria-modal="true"
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-xs"
            onClick={(e) => {
                if (e.target === e.currentTarget) onOpenChange(false);
            }}
        >
            <div className="max-h-[85vh] w-full max-w-3xl overflow-y-auto rounded-3xl border border-border bg-card p-6 shadow-2xl">
                <div className="mb-4 flex items-center justify-between gap-2">
                    <h2 className="flex items-center gap-2 text-base font-semibold text-foreground">
                        <BookText className="size-4 text-primary" />
                        {t('prompts.title')}
                    </h2>
                    <button
                        type="button"
                        onClick={() => onOpenChange(false)}
                        className="rounded-lg p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
                        aria-label="Close"
                    >
                        <X className="size-4" />
                    </button>
                </div>

                <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                    <div className="space-y-3">
                        <div className="flex items-center justify-between">
                            <span className="text-xs font-semibold text-muted-foreground">{t('prompts.listTitle')}</span>
                            <Button type="button" size="sm" variant="outline" className="h-7 rounded-lg text-xs" onClick={resetForm}>
                                <Plus className="size-3.5" />
                                {t('prompts.newBtn')}
                            </Button>
                        </div>
                        {isLoading ? (
                            <div className="flex justify-center py-8 text-muted-foreground">
                                <Loader2 className="size-4 animate-spin" />
                            </div>
                        ) : prompts.length === 0 ? (
                            <div className="rounded-2xl border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
                                {t('prompts.empty')}
                            </div>
                        ) : (
                            <div className="max-h-96 space-y-2 overflow-y-auto pr-1">
                                {prompts.map((tpl) => (
                                    <div key={tpl.id} className="space-y-2 rounded-2xl border border-border bg-muted/25 p-3">
                                        <div className="flex items-start justify-between gap-2">
                                            <div>
                                                <div className="flex items-center gap-1.5">
                                                    <span className="text-xs font-semibold text-foreground">{tpl.name}</span>
                                                    <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">
                                                        v{tpl.version}
                                                    </Badge>
                                                </div>
                                                <p className="font-mono text-[11px] text-muted-foreground">{tpl.slug}</p>
                                            </div>
                                            <div className="flex items-center gap-1">
                                                <Button
                                                    type="button"
                                                    variant="ghost"
                                                    size="sm"
                                                    className="h-7 px-2 text-xs"
                                                    onClick={() => void handleCopyCurl(tpl)}
                                                >
                                                    {copiedSlug === tpl.slug ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                                                </Button>
                                                <Button
                                                    type="button"
                                                    variant="ghost"
                                                    size="sm"
                                                    className="h-7 px-2 text-xs text-destructive"
                                                    onClick={() => void deleteMut.mutateAsync(tpl.id)}
                                                >
                                                    <Trash2 className="size-3.5" />
                                                </Button>
                                            </div>
                                        </div>
                                        {(tpl.variables ?? []).length > 0 && (
                                            <div className="grid grid-cols-2 gap-1.5">
                                                {tpl.variables.map((v) => (
                                                    <Input
                                                        key={v}
                                                        placeholder={`{{${v}}}`}
                                                        value={varValues[v] ?? ''}
                                                        onChange={(e) => setVarValues((prev) => ({ ...prev, [v]: e.target.value }))}
                                                        className="h-7 rounded-lg text-[11px]"
                                                    />
                                                ))}
                                            </div>
                                        )}
                                        <div className="flex gap-1.5">
                                            <Button
                                                type="button"
                                                size="sm"
                                                className="h-7 flex-1 rounded-lg text-xs"
                                                onClick={() => {
                                                    onApply(tpl, varValues);
                                                    onOpenChange(false);
                                                }}
                                            >
                                                {t('prompts.applyBtn')}
                                            </Button>
                                            <Button
                                                type="button"
                                                size="sm"
                                                variant="outline"
                                                className="h-7 rounded-lg text-xs"
                                                onClick={() => startEdit(tpl)}
                                            >
                                                {t('prompts.editBtn')}
                                            </Button>
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                    </div>

                    <div className="space-y-3 rounded-2xl border border-border bg-card p-3.5">
                        <h4 className="text-xs font-semibold text-foreground">
                            {editingId ? t('prompts.editTitle') : t('prompts.createTitle')}
                        </h4>
                        <div className="grid grid-cols-2 gap-2">
                            <div className="space-y-1">
                                <Label className="text-[11px]">{t('prompts.slugLabel')}</Label>
                                <Input
                                    value={slug}
                                    onChange={(e) => setSlug(e.target.value)}
                                    placeholder="support-agent"
                                    className="h-8 rounded-xl font-mono text-xs"
                                />
                            </div>
                            <div className="space-y-1">
                                <Label className="text-[11px]">{t('prompts.nameLabel')}</Label>
                                <Input
                                    value={name}
                                    onChange={(e) => setName(e.target.value)}
                                    placeholder="Support Agent"
                                    className="h-8 rounded-xl text-xs"
                                />
                            </div>
                        </div>
                        <div className="space-y-1">
                            <Label className="text-[11px]">{t('prompts.modelLabel')}</Label>
                            <Input
                                value={defaultModel}
                                onChange={(e) => setDefaultModel(e.target.value)}
                                placeholder="gpt-4o-mini"
                                className="h-8 rounded-xl text-xs"
                            />
                        </div>
                        <div className="space-y-1">
                            <Label className="text-[11px]">{t('prompts.systemLabel')}</Label>
                            <textarea
                                rows={4}
                                value={systemPrompt}
                                onChange={(e) => setSystemPrompt(e.target.value)}
                                placeholder="You are a {{role}} assistant..."
                                className="w-full rounded-xl border border-input bg-background px-2.5 py-2 text-xs outline-hidden focus:ring-2 focus:ring-ring"
                            />
                        </div>
                        <div className="space-y-1">
                            <Label className="text-[11px]">{t('prompts.userTemplateLabel')}</Label>
                            <textarea
                                rows={2}
                                value={userTemplate}
                                onChange={(e) => setUserTemplate(e.target.value)}
                                placeholder="Analyze: {{input}}"
                                className="w-full rounded-xl border border-input bg-background px-2.5 py-2 text-xs outline-hidden focus:ring-2 focus:ring-ring"
                            />
                        </div>
                        <Button type="button" size="sm" className="h-8 w-full rounded-xl text-xs" onClick={() => void handleSave()} disabled={saving}>
                            {saving && <Loader2 className="size-3.5 animate-spin" />}
                            {t('prompts.saveBtn')}
                        </Button>
                    </div>
                </div>
            </div>
        </div>
    );
}

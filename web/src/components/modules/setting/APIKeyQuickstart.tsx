import { useMemo, useState } from 'react';
import { useTranslations } from 'use-intl';
import { Check, Copy, Terminal, X } from 'lucide-react';
import { toast } from 'sonner';
import { useGroupList } from '@/api/group';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { cn } from '@/lib/utils';
import { buildQuickstartSnippet, QUICKSTART_TARGETS, type QuickstartTarget } from './apiKeyQuickstart';

export function APIKeyQuickstart({
    apiKeyValue,
    apiKeyName,
    defaultModel,
    inline = false,
    onClose,
}: {
    apiKeyValue?: string;
    apiKeyName?: string;
    defaultModel?: string;
    inline?: boolean;
    onClose?: () => void;
}) {
    const t = useTranslations('setting');
    const { data: groups = [] } = useGroupList();
    const modelOptions = useMemo(() => {
        const set = new Set<string>();
        if (defaultModel?.trim()) set.add(defaultModel.trim());
        for (const group of groups) {
            if (group.name?.trim()) set.add(group.name.trim());
        }
        return Array.from(set);
    }, [defaultModel, groups]);

    const [target, setTarget] = useState<QuickstartTarget>('claude_code');
    const [selectedModel, setSelectedModel] = useState<string>(() => defaultModel?.trim() || '');
    const [copied, setCopied] = useState(false);

    const origin = typeof window !== 'undefined' ? window.location.origin : 'https://your-domain.example';
    const effectiveModel = selectedModel || modelOptions[0] || undefined;

    const snippet = useMemo(
        () => buildQuickstartSnippet({
            target,
            origin,
            apiKey: apiKeyValue,
            model: effectiveModel,
        }),
        [apiKeyValue, effectiveModel, origin, target],
    );

    const handleCopy = async () => {
        try {
            await navigator.clipboard.writeText(snippet.code);
            setCopied(true);
            toast.success(t('apiKey.quickstart.copied'));
            window.setTimeout(() => setCopied(false), 1600);
        } catch {
            toast.error(t('apiKey.quickstart.copyFailed'));
        }
    };

    return (
        <div className={cn('flex flex-col gap-3', inline ? 'rounded-2xl border border-border/60 bg-muted/30 p-3' : '')}>
            {!inline && (
                <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                        <Terminal className="size-4 shrink-0 text-primary" />
                        <div className="min-w-0">
                            <h3 className="truncate text-sm font-semibold text-card-foreground">
                                {t('apiKey.quickstart.title')}
                                {apiKeyName ? ` · ${apiKeyName}` : ''}
                            </h3>
                            <p className="truncate text-xs text-muted-foreground">{t('apiKey.quickstart.subtitle')}</p>
                        </div>
                    </div>
                    {onClose && (
                        <button
                            type="button"
                            onClick={onClose}
                            aria-label="Close"
                            className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                        >
                            <X className="size-4" />
                        </button>
                    )}
                </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-1 rounded-xl bg-muted/60 p-1">
                    {QUICKSTART_TARGETS.map((item) => (
                        <button
                            key={item}
                            type="button"
                            onClick={() => setTarget(item)}
                            className={cn(
                                'rounded-lg px-2.5 py-1 text-xs font-medium transition-colors',
                                target === item
                                    ? 'bg-background text-foreground shadow-2xs'
                                    : 'text-muted-foreground hover:text-foreground',
                            )}
                        >
                            {t(`apiKey.quickstart.targets.${item}`)}
                        </button>
                    ))}
                </div>

                {modelOptions.length > 0 && (
                    <Select
                        value={effectiveModel || modelOptions[0]}
                        onValueChange={(value) => setSelectedModel(value)}
                    >
                        <SelectTrigger className="h-8 w-full rounded-xl text-xs sm:w-44">
                            <SelectValue placeholder={t('apiKey.quickstart.modelPlaceholder')} />
                        </SelectTrigger>
                        <SelectContent>
                            {modelOptions.map((name) => (
                                <SelectItem key={name} value={name} className="text-xs">
                                    {name}
                                </SelectItem>
                            ))}
                        </SelectContent>
                    </Select>
                )}
            </div>

            <div className="relative overflow-hidden rounded-xl border border-border/70 bg-background/90">
                <div className="flex items-center justify-between border-b border-border/60 bg-muted/40 px-3 py-1.5 text-[11px] text-muted-foreground">
                    <span>{snippet.filename ?? snippet.language}</span>
                    <button
                        type="button"
                        onClick={() => void handleCopy()}
                        className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 font-medium text-foreground transition-colors hover:bg-muted"
                    >
                        {copied ? <Check className="size-3.5 text-emerald-500" /> : <Copy className="size-3.5" />}
                        {copied ? t('apiKey.quickstart.copied') : t('apiKey.quickstart.copy')}
                    </button>
                </div>
                <pre className="max-h-56 overflow-auto p-3 font-mono text-xs leading-relaxed text-foreground">
                    <code>{snippet.code}</code>
                </pre>
            </div>

            {!apiKeyValue && (
                <p className="text-[11px] text-muted-foreground">{t('apiKey.quickstart.placeholderHint')}</p>
            )}
        </div>
    );
}

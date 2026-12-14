import { useMemo, useState } from 'react';
import { useTranslations } from 'use-intl';
import { toast } from 'sonner';
import { ExternalLink, KeyRound, Loader2 } from 'lucide-react';
import {
    useBeginPluginSignIn,
    useCompletePluginSignIn,
    usePluginProviders,
    type PluginAuthMethod,
    type PluginSignInBeginResponse,
} from '@/api/plugin';
import { useSettingStore } from '@/stores/setting';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import {
    MorphingDialog,
    MorphingDialogContainer,
    MorphingDialogContent,
    MorphingDialogDescription,
    MorphingDialogTitle,
    MorphingDialogTrigger,
    useMorphingDialog,
} from '@/components/ui/morphing-dialog';

function localizedLabel(base: string, map?: Record<string, string>, locale?: string) {
    if (!map) return base;
    if (locale === 'zh_hant') return map['zh-TW'] || map['zh-Hant'] || map.zh || base;
    if (locale === 'zh_hans') return map.zh || map['zh-CN'] || base;
    return base;
}

export function PluginSignInDialog({
    channelId,
    providerId,
    existingKeyNames,
    onImported,
}: {
    channelId: number;
    providerId: string;
    existingKeyNames: string[];
    onImported?: () => void;
}) {
    const t = useTranslations('channel.form');

    return (
        <MorphingDialog>
            <MorphingDialogTrigger className="inline-flex">
                <Button type="button" size="sm" variant="outline" className="h-8 rounded-lg px-2.5 text-xs gap-1.5">
                    <KeyRound className="size-3.5" />
                    {t('pluginSignInBtn')}
                </Button>
            </MorphingDialogTrigger>
            <MorphingDialogContainer>
                <MorphingDialogContent className="relative w-full max-w-lg rounded-2xl border bg-card p-6 shadow-lg">
                    <PluginSignInDialogBody
                        channelId={channelId}
                        providerId={providerId}
                        existingKeyNames={existingKeyNames}
                        onImported={onImported}
                    />
                </MorphingDialogContent>
            </MorphingDialogContainer>
        </MorphingDialog>
    );
}

function PluginSignInDialogBody({
    channelId,
    providerId,
    existingKeyNames,
    onImported,
}: {
    channelId: number;
    providerId: string;
    existingKeyNames: string[];
    onImported?: () => void;
}) {
    const t = useTranslations('channel.form');
    const locale = useSettingStore((s) => s.locale);
    const { setIsOpen } = useMorphingDialog();
    const providersQuery = usePluginProviders();
    const beginMutation = useBeginPluginSignIn();
    const completeMutation = useCompletePluginSignIn();

    const provider = useMemo(
        () => (providersQuery.data ?? []).find((p) => p.id === providerId),
        [providersQuery.data, providerId],
    );
    const methods = provider?.methods ?? [];

    const nextDefaultName = () => {
        let n = existingKeyNames.length + 1;
        while (existingKeyNames.includes(`key-${n}`)) n += 1;
        return `key-${n}`;
    };

    const [methodIdx, setMethodIdx] = useState(0);
    const [keyName, setKeyName] = useState(nextDefaultName);
    const [apiKeyInput, setApiKeyInput] = useState('');
    const [promptInputs, setPromptInputs] = useState<Record<string, string>>({});
    const [pendingSession, setPendingSession] = useState<PluginSignInBeginResponse | null>(null);
    const [callbackCode, setCallbackCode] = useState('');

    const activeMethod: PluginAuthMethod | undefined = methods[methodIdx] ?? methods[0];

    const resetFlow = () => {
        setPendingSession(null);
        setCallbackCode('');
        setApiKeyInput('');
        setPromptInputs({});
        setKeyName(nextDefaultName());
    };

    const handleComplete = (session: string, code: string) => {
        completeMutation.mutate(
            {
                channel_id: channelId,
                name: keyName.trim() || nextDefaultName(),
                session,
                code: code.trim(),
            },
            {
                onSuccess: (saved) => {
                    toast.success(t('pluginSignInSuccess', { name: saved.name }));
                    resetFlow();
                    setIsOpen(false);
                    onImported?.();
                },
                onError: (err) => toast.error(err.message),
            },
        );
    };

    const handleBegin = () => {
        if (!activeMethod) return;
        const trimmedName = keyName.trim() || nextDefaultName();
        const inputs: Record<string, unknown> = { ...promptInputs };
        if (activeMethod.type === 'api' && !activeMethod.keyless && !activeMethod.key_asked) {
            inputs.key = apiKeyInput.trim();
        }
        beginMutation.mutate(
            {
                channel_id: channelId,
                name: trimmedName,
                method_index: activeMethod.index,
                inputs,
            },
            {
                onSuccess: (res) => {
                    if (res.error) {
                        toast.error(res.error);
                        return;
                    }
                    if (res.done && res.saved) {
                        toast.success(t('pluginSignInSuccess', { name: res.saved.name }));
                        resetFlow();
                        setIsOpen(false);
                        onImported?.();
                        return;
                    }
                    setPendingSession(res);
                },
                onError: (err) => toast.error(err.message),
            },
        );
    };

    return (
        <>
            <MorphingDialogTitle className="text-base font-semibold">
                {t('pluginSignInTitle', { provider: provider?.name || providerId })}
            </MorphingDialogTitle>
            <MorphingDialogDescription className="mt-1 text-xs text-muted-foreground">
                {t('pluginSignInHint')}
            </MorphingDialogDescription>

            {!provider ? (
                <p className="mt-4 text-xs text-destructive">{t('pluginNotLoaded', { provider: providerId })}</p>
            ) : !pendingSession ? (
                <div className="mt-4 space-y-3">
                    <div className="space-y-1.5">
                        <Label>{t('keyName')}</Label>
                        <Input
                            value={keyName}
                            onChange={(e) => setKeyName(e.target.value)}
                            placeholder="key-1"
                            className="rounded-xl"
                        />
                    </div>

                    {methods.length > 0 && (
                        <div className="space-y-1.5">
                            <Label>{t('pluginAuthMethod')}</Label>
                            <Select value={String(activeMethod?.index ?? 0)} onValueChange={(v) => setMethodIdx(Number(v))}>
                                <SelectTrigger className="rounded-xl">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    {methods.map((m) => (
                                        <SelectItem key={m.index} value={String(m.index)}>
                                            {localizedLabel(m.label, m.labels, locale)}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </div>
                    )}

                    {activeMethod?.type === 'api' && !activeMethod.keyless && !activeMethod.key_asked && (
                        <div className="space-y-1.5">
                            <Label>{localizedLabel(activeMethod.label, activeMethod.labels, locale)}</Label>
                            <Input
                                type="password"
                                autoComplete="off"
                                value={apiKeyInput}
                                onChange={(e) => setApiKeyInput(e.target.value)}
                                placeholder={activeMethod.placeholder || 'sk-...'}
                                className="rounded-xl font-mono text-xs"
                            />
                        </div>
                    )}

                    {(activeMethod?.prompts ?? []).map((p) => (
                        <div key={p.key} className="space-y-1.5">
                            <Label>{localizedLabel(p.message, p.messages, locale)}</Label>
                            <Input
                                type={p.type === 'password' ? 'password' : 'text'}
                                autoComplete="off"
                                value={promptInputs[p.key] ?? ''}
                                onChange={(e) => setPromptInputs((prev) => ({ ...prev, [p.key]: e.target.value }))}
                                placeholder={p.placeholder || ''}
                                className="rounded-xl text-xs"
                            />
                        </div>
                    ))}

                    <div className="flex justify-end gap-2 pt-2">
                        <Button type="button" variant="outline" onClick={() => setIsOpen(false)} className="rounded-xl">
                            {t('pluginCancel')}
                        </Button>
                        <Button
                            type="button"
                            disabled={beginMutation.isPending || !activeMethod}
                            onClick={handleBegin}
                            className="rounded-xl gap-1.5"
                        >
                            {beginMutation.isPending && <Loader2 className="size-3.5 animate-spin" />}
                            {t('pluginStartAuth')}
                        </Button>
                    </div>
                </div>
            ) : (
                <div className="mt-4 space-y-3">
                    {pendingSession.url && (
                        <div className="rounded-xl border border-border bg-muted/30 p-3 space-y-2">
                            <a
                                href={pendingSession.url}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="inline-flex items-center gap-1.5 text-xs font-medium text-primary hover:underline break-all"
                            >
                                <ExternalLink className="size-3.5 shrink-0" />
                                {pendingSession.url}
                            </a>
                            {pendingSession.instructions && (
                                <p className="text-xs text-muted-foreground whitespace-pre-wrap">{pendingSession.instructions}</p>
                            )}
                        </div>
                    )}

                    {pendingSession.wait_mode !== 'auto' && (
                        <div className="space-y-1.5">
                            <Label>{t('pluginCallbackLabel')}</Label>
                            <Input
                                value={callbackCode}
                                onChange={(e) => setCallbackCode(e.target.value)}
                                placeholder={t('pluginCallbackPlaceholder')}
                                className="rounded-xl font-mono text-xs"
                            />
                        </div>
                    )}

                    <div className="flex justify-end gap-2 pt-2">
                        <Button type="button" variant="outline" onClick={resetFlow} className="rounded-xl">
                            {t('pluginBack')}
                        </Button>
                        <Button
                            type="button"
                            disabled={completeMutation.isPending || (pendingSession.wait_mode !== 'auto' && !callbackCode.trim())}
                            onClick={() => handleComplete(pendingSession.session!, callbackCode)}
                            className="rounded-xl gap-1.5"
                        >
                            {completeMutation.isPending && <Loader2 className="size-3.5 animate-spin" />}
                            {pendingSession.wait_mode === 'auto' ? t('pluginConfirmDeviceAuth') : t('pluginFinishSignIn')}
                        </Button>
                    </div>
                </div>
            )}
        </>
    );
}

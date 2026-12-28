import { useEffect, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { SettingKey, useSetSetting, useSettingList } from '@/api/setting';
import { toast } from 'sonner';

const TOKEN_CONFIGURED = '__configured__';

export function OAuthSettingsTab() {
    const t = useTranslations('setting.security.oauth');
    const { data: settings } = useSettingList();
    const setSetting = useSetSetting();
    const initialized = useRef(false);

    const [callbackBase, setCallbackBase] = useState('');
    const [ghEnabled, setGhEnabled] = useState(false);
    const [ghId, setGhId] = useState('');
    const [ghSecret, setGhSecret] = useState('');
    const [ghSecretSet, setGhSecretSet] = useState(false);
    const [ggEnabled, setGgEnabled] = useState(false);
    const [ggId, setGgId] = useState('');
    const [ggSecret, setGgSecret] = useState('');
    const [ggSecretSet, setGgSecretSet] = useState(false);
    const [ldEnabled, setLdEnabled] = useState(false);
    const [ldId, setLdId] = useState('');
    const [ldSecret, setLdSecret] = useState('');
    const [ldSecretSet, setLdSecretSet] = useState(false);
    const [oidcEnabled, setOidcEnabled] = useState(false);
    const [oidcName, setOidcName] = useState('');
    const [oidcIssuer, setOidcIssuer] = useState('');
    const [oidcId, setOidcId] = useState('');
    const [oidcSecret, setOidcSecret] = useState('');
    const [oidcSecretSet, setOidcSecretSet] = useState(false);
    const [oidcDomains, setOidcDomains] = useState('');

    useEffect(() => {
        if (!settings || initialized.current) return;
        initialized.current = true;
        const get = (k: string) => settings.find((s) => s.key === k)?.value ?? '';
        queueMicrotask(() => {
            setCallbackBase(get(SettingKey.OAuthCallbackBaseURL));
            setGhEnabled(get(SettingKey.OAuthGitHubEnabled) === 'true');
            setGhId(get(SettingKey.OAuthGitHubClientID));
            setGhSecretSet(get(SettingKey.OAuthGitHubClientSecret) === TOKEN_CONFIGURED);
            setGgEnabled(get(SettingKey.OAuthGoogleEnabled) === 'true');
            setGgId(get(SettingKey.OAuthGoogleClientID));
            setGgSecretSet(get(SettingKey.OAuthGoogleClientSecret) === TOKEN_CONFIGURED);
            setLdEnabled(get(SettingKey.OAuthLinuxDOEnabled) === 'true');
            setLdId(get(SettingKey.OAuthLinuxDOClientID));
            setLdSecretSet(get(SettingKey.OAuthLinuxDOClientSecret) === TOKEN_CONFIGURED);
            setOidcEnabled(get(SettingKey.OAuthOIDCEnabled) === 'true');
            setOidcName(get(SettingKey.OAuthOIDCName));
            setOidcIssuer(get(SettingKey.OAuthOIDCIssuer));
            setOidcId(get(SettingKey.OAuthOIDCClientID));
            setOidcSecretSet(get(SettingKey.OAuthOIDCClientSecret) === TOKEN_CONFIGURED);
            setOidcDomains(get(SettingKey.OAuthOIDCAutoOrgDomains));
        });
    }, [settings]);

    const save = (key: string, value: string, onOk?: () => void) => {
        setSetting.mutate(
            { key, value },
            {
                onSuccess: () => {
                    toast.success(t('saved'));
                    onOk?.();
                },
                onError: (err) => toast.error(err.message),
            },
        );
    };

    const secretPlaceholder = (configured: boolean) => (configured ? t('secretConfigured') : 'Client Secret');

    return (
        <div className="space-y-4 pt-3 text-xs">
            <div className="space-y-1">
                <label className="text-muted-foreground">{t('callbackBase')}</label>
                <Input
                    className="h-8 rounded-xl text-xs"
                    placeholder="https://tt.xjj.se"
                    value={callbackBase}
                    onChange={(e) => setCallbackBase(e.target.value)}
                    onBlur={() => save(SettingKey.OAuthCallbackBaseURL, callbackBase)}
                />
            </div>

            {/* GitHub */}
            <div className="space-y-2 rounded-xl border border-border/60 p-3">
                <label className="flex items-center justify-between font-medium">
                    <span>GitHub OAuth2</span>
                    <Switch checked={ghEnabled} onCheckedChange={(v) => { setGhEnabled(v); save(SettingKey.OAuthGitHubEnabled, String(v)); }} />
                </label>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <Input className="h-8 rounded-xl text-xs" placeholder="Client ID" value={ghId} onChange={(e) => setGhId(e.target.value)} onBlur={() => save(SettingKey.OAuthGitHubClientID, ghId)} />
                    <Input type="password" className="h-8 rounded-xl text-xs" placeholder={secretPlaceholder(ghSecretSet)} value={ghSecret} onChange={(e) => setGhSecret(e.target.value)} onBlur={() => { if (ghSecret.trim()) save(SettingKey.OAuthGitHubClientSecret, ghSecret, () => { setGhSecretSet(true); setGhSecret(''); }); }} />
                </div>
            </div>

            {/* Google */}
            <div className="space-y-2 rounded-xl border border-border/60 p-3">
                <label className="flex items-center justify-between font-medium">
                    <span>Google OAuth2</span>
                    <Switch checked={ggEnabled} onCheckedChange={(v) => { setGgEnabled(v); save(SettingKey.OAuthGoogleEnabled, String(v)); }} />
                </label>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <Input className="h-8 rounded-xl text-xs" placeholder="Client ID" value={ggId} onChange={(e) => setGgId(e.target.value)} onBlur={() => save(SettingKey.OAuthGoogleClientID, ggId)} />
                    <Input type="password" className="h-8 rounded-xl text-xs" placeholder={secretPlaceholder(ggSecretSet)} value={ggSecret} onChange={(e) => setGgSecret(e.target.value)} onBlur={() => { if (ggSecret.trim()) save(SettingKey.OAuthGoogleClientSecret, ggSecret, () => { setGgSecretSet(true); setGgSecret(''); }); }} />
                </div>
            </div>

            {/* LinuxDO */}
            <div className="space-y-2 rounded-xl border border-border/60 p-3">
                <label className="flex items-center justify-between font-medium">
                    <span>LinuxDO OAuth2</span>
                    <Switch checked={ldEnabled} onCheckedChange={(v) => { setLdEnabled(v); save(SettingKey.OAuthLinuxDOEnabled, String(v)); }} />
                </label>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <Input className="h-8 rounded-xl text-xs" placeholder="Client ID" value={ldId} onChange={(e) => setLdId(e.target.value)} onBlur={() => save(SettingKey.OAuthLinuxDOClientID, ldId)} />
                    <Input type="password" className="h-8 rounded-xl text-xs" placeholder={secretPlaceholder(ldSecretSet)} value={ldSecret} onChange={(e) => setLdSecret(e.target.value)} onBlur={() => { if (ldSecret.trim()) save(SettingKey.OAuthLinuxDOClientSecret, ldSecret, () => { setLdSecretSet(true); setLdSecret(''); }); }} />
                </div>
            </div>

            {/* Enterprise OIDC */}
            <div className="space-y-2 rounded-xl border border-border/60 p-3">
                <label className="flex items-center justify-between font-medium">
                    <span>{t('oidcTitle')}</span>
                    <Switch checked={oidcEnabled} onCheckedChange={(v) => { setOidcEnabled(v); save(SettingKey.OAuthOIDCEnabled, String(v)); }} />
                </label>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <Input className="h-8 rounded-xl text-xs" placeholder={t('oidcNamePlaceholder')} value={oidcName} onChange={(e) => setOidcName(e.target.value)} onBlur={() => save(SettingKey.OAuthOIDCName, oidcName)} />
                    <Input className="h-8 rounded-xl text-xs" placeholder="https://sso.company.com" value={oidcIssuer} onChange={(e) => setOidcIssuer(e.target.value)} onBlur={() => save(SettingKey.OAuthOIDCIssuer, oidcIssuer)} />
                    <Input className="h-8 rounded-xl text-xs" placeholder="Client ID" value={oidcId} onChange={(e) => setOidcId(e.target.value)} onBlur={() => save(SettingKey.OAuthOIDCClientID, oidcId)} />
                    <Input type="password" className="h-8 rounded-xl text-xs" placeholder={secretPlaceholder(oidcSecretSet)} value={oidcSecret} onChange={(e) => setOidcSecret(e.target.value)} onBlur={() => { if (oidcSecret.trim()) save(SettingKey.OAuthOIDCClientSecret, oidcSecret, () => { setOidcSecretSet(true); setOidcSecret(''); }); }} />
                </div>
                <Input className="h-8 rounded-xl text-xs" placeholder={t('autoOrgDomains')} value={oidcDomains} onChange={(e) => setOidcDomains(e.target.value)} onBlur={() => save(SettingKey.OAuthOIDCAutoOrgDomains, oidcDomains)} />
            </div>
        </div>
    );
}

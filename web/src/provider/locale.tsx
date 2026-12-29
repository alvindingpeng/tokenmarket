import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import { IntlProvider, type AbstractIntlMessages } from 'use-intl';
import { useSettingStore, type Locale } from '@/stores/setting';
import { localeTierURLs } from 'virtual:locale-tiers';

const locales = {
    zh_hans: { tag: 'zh-Hans', urls: localeTierURLs.zh_hans, unavailable: '语言加载失败。', reload: '重新加载' },
    zh_hant: { tag: 'zh-Hant', urls: localeTierURLs.zh_hant, unavailable: '語言載入失敗。', reload: '重新載入' },
    en: { tag: 'en', urls: localeTierURLs.en, unavailable: 'Could not load the language.', reload: 'Reload' },
} satisfies Record<Locale, { tag: string; urls: { core: string; app: string }; unavailable: string; reload: string }>;

const coreCatalogs = new Map<Locale, Promise<AbstractIntlMessages>>();
const appCatalogs = new Map<Locale, Promise<AbstractIntlMessages>>();

function fetchJSON(cache: Map<Locale, Promise<AbstractIntlMessages>>, locale: Locale, url: string) {
    let request = cache.get(locale);
    if (!request) {
        request = fetch(url).then(async (response) => {
            if (!response.ok) throw new Error(`Locale request failed: ${response.status}`);
            return (await response.json()) as AbstractIntlMessages;
        }).catch((error: unknown) => {
            cache.delete(locale);
            throw error;
        });
        cache.set(locale, request);
    }
    return request;
}

function loadCoreMessages(locale: Locale) {
    return fetchJSON(coreCatalogs, locale, locales[locale].urls.core);
}

function loadAppMessages(locale: Locale) {
    return fetchJSON(appCatalogs, locale, locales[locale].urls.app);
}

const LocaleTierContext = createContext<{ appReady: boolean; ensureAppLocale: () => void }>({
    appReady: false,
    ensureAppLocale: () => undefined,
});

export function useLocaleTier() {
    return useContext(LocaleTierContext);
}

// preloadPreferredLocale 在 React 挂载前立即触发轻量核心语言包下载（~18KB），首屏不再阻塞在 165KB 全量包上。
export function preloadPreferredLocale() {
    const preference = useSettingStore.getState().locale;
    const locale: Locale = Object.hasOwn(locales, preference) ? preference : 'zh_hans';
    void loadCoreMessages(locale).catch(() => undefined);
}

export function LocaleProvider({ children }: { children: ReactNode }) {
    const preference = useSettingStore((state) => state.locale);
    const locale = Object.hasOwn(locales, preference) ? preference : 'zh_hans';
    const [active, setActive] = useState<{ locale: Locale; messages: AbstractIntlMessages; hasApp: boolean }>();
    const [failed, setFailed] = useState<Locale>();
    const [wantApp, setWantApp] = useState(false);

    useEffect(() => {
        let current = true;
        void loadCoreMessages(locale).then(
            (coreMsgs) => {
                if (!current) return;
                setActive((prev) =>
                    prev && prev.locale === locale && prev.hasApp
                        ? prev
                        : { locale, messages: coreMsgs, hasApp: false },
                );
                setFailed(undefined);
            },
            () => {
                if (current) setFailed(locale);
            },
        );
        return () => {
            current = false;
        };
    }, [locale]);

    // Authenticated routes call ensureAppLocale() immediately; guest pages warm up in idle time.
    useEffect(() => {
        if (!wantApp) return;
        let current = true;
        void Promise.all([loadCoreMessages(locale), loadAppMessages(locale)]).then(
            ([coreMsgs, appMsgs]) => {
                if (!current) return;
                setActive({ locale, messages: { ...coreMsgs, ...appMsgs }, hasApp: true });
                setFailed(undefined);
            },
            () => {
                if (current) setFailed(locale);
            },
        );
        return () => {
            current = false;
        };
    }, [locale, wantApp]);

    const displayed = locales[active?.locale ?? locale];
    const showError = failed === locale;
    const appReady = Boolean(active && active.locale === locale && active.hasApp);

    useEffect(() => {
        document.documentElement.lang = displayed.tag;
        if (showError) document.getElementById('initial-loader')?.remove();
    }, [displayed.tag, showError]);

    return (
        <LocaleTierContext.Provider value={{ appReady, ensureAppLocale: () => setWantApp(true) }}>
            {active && (
                <IntlProvider locale={displayed.tag} messages={active.messages} timeZone="Asia/Shanghai">
                    {children}
                </IntlProvider>
            )}
            {showError && (
                <div role="alert" className="fixed inset-x-4 bottom-4 z-50 mx-auto flex w-fit items-center gap-3 rounded-md border bg-background p-3 text-sm shadow">
                    <span>{displayed.unavailable}</span>
                    <button type="button" className="underline" onClick={() => window.location.reload()}>
                        {displayed.reload}
                    </button>
                </div>
            )}
        </LocaleTierContext.Provider>
    );
}

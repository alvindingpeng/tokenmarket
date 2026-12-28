import { useEffect, useRef } from 'react';

declare global {
    interface Window {
        turnstile?: {
            render: (el: HTMLElement, opts: {
                sitekey: string;
                callback: (token: string) => void;
                'expired-callback'?: () => void;
                'error-callback'?: () => void;
                theme?: 'auto' | 'light' | 'dark';
            }) => string;
            reset: (widgetId?: string) => void;
            remove: (widgetId: string) => void;
        };
    }
}

const SCRIPT_ID = 'cf-turnstile-script';

export function TurnstileWidget({
    siteKey,
    resetKey,
    onVerify,
    onExpire,
}: {
    siteKey: string;
    resetKey?: number;
    onVerify: (token: string) => void;
    onExpire: () => void;
}) {
    const containerRef = useRef<HTMLDivElement | null>(null);
    const widgetIdRef = useRef<string | null>(null);
    const callbacksRef = useRef({ onVerify, onExpire });
    useEffect(() => {
        callbacksRef.current = { onVerify, onExpire };
    }, [onVerify, onExpire]);

    useEffect(() => {
        if (!siteKey) return;
        let cancelled = false;

        const render = () => {
            if (cancelled || !containerRef.current || !window.turnstile) return;
            if (widgetIdRef.current) {
                try { window.turnstile.remove(widgetIdRef.current); } catch { /* noop */ }
                widgetIdRef.current = null;
            }
            widgetIdRef.current = window.turnstile.render(containerRef.current, {
                sitekey: siteKey,
                theme: 'auto',
                callback: (tok) => callbacksRef.current.onVerify(tok),
                'expired-callback': () => callbacksRef.current.onExpire(),
                'error-callback': () => callbacksRef.current.onExpire(),
            });
        };

        if (window.turnstile) {
            render();
        } else {
            let script = document.getElementById(SCRIPT_ID) as HTMLScriptElement | null;
            if (!script) {
                script = document.createElement('script');
                script.id = SCRIPT_ID;
                script.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';
                script.async = true;
                script.defer = true;
                document.head.appendChild(script);
            }
            script.addEventListener('load', render);
            return () => {
                cancelled = true;
                script?.removeEventListener('load', render);
                if (widgetIdRef.current && window.turnstile) {
                    try { window.turnstile.remove(widgetIdRef.current); } catch { /* noop */ }
                    widgetIdRef.current = null;
                }
            };
        }

        return () => {
            cancelled = true;
            if (widgetIdRef.current && window.turnstile) {
                try { window.turnstile.remove(widgetIdRef.current); } catch { /* noop */ }
                widgetIdRef.current = null;
            }
        };
    }, [siteKey]);

    useEffect(() => {
        if (resetKey && widgetIdRef.current && window.turnstile) {
            try { window.turnstile.reset(widgetIdRef.current); } catch { /* noop */ }
        }
    }, [resetKey]);

    if (!siteKey) return null;
    return <div ref={containerRef} className="flex justify-center" />;
}

/// <reference types="vite/client" />

declare module 'virtual:locale-tiers' {
    export const localeTierURLs: Record<
        'zh_hans' | 'zh_hant' | 'en',
        { core: string; app: string }
    >;
}

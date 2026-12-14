import type { Page } from '@/stores/app';

// pageImports 统一定义页面懒加载和导航预加载使用的模块入口。
export const pageImports = {
    home: () => import('@/components/modules/home'),
    market: () => import('@/components/modules/market'),
    playground: () => import('@/components/modules/playground'),
    channel: () => import('@/components/modules/channel'),
    accounts: () => import('@/components/modules/accounts'),
    plugins: () => import('@/components/modules/plugins'),
    group: () => import('@/components/modules/group'),
    model: () => import('@/components/modules/model'),
    ops: () => import('@/components/modules/ops'),
    share: () => import('@/components/modules/share'),
    wallet: () => import('@/components/modules/wallet'),
    withdrawals: () => import('@/components/modules/withdrawals'),
    billing: () => import('@/components/modules/billing'),
    apikey: () => import('@/components/modules/apikey'),
    log: () => import('@/components/modules/log'),
    notification: () => import('@/components/modules/notification'),
    webhook: () => import('@/components/modules/webhook'),
    tickets: () => import('@/components/modules/tickets'),
    analytics: () => import('@/components/modules/analytics'),
    setting: () => import('@/components/modules/setting'),
};

// preloadPage 根据导航意图提前加载对应页面模块。
export function preloadPage(page: Page) {
    void pageImports[page]();
}

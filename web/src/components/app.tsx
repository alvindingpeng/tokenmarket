import { lazy, Suspense, useDeferredValue, useEffect, useMemo, useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { useAuth } from '@/api/user';
import {
    apiKeyDashboardStatsQueryOptions,
    apiKeyListQueryOptions,
    groupListQueryOptions,
    modelListQueryOptions,
    statsHomeQueryOptions,
} from '@/api/queries';
import { userManageListQueryOptions } from '@/api/usermanage';
import { AppShell } from '@/components/app-shell';
import { AtelierShell } from '@/components/templates/atelier/AtelierShell';
import { CommandPalette } from '@/components/command-palette';
import { ErrorBoundary } from '@/components/common/ErrorBoundary';
import { LoginForm } from '@/components/modules/login';
import { LandingPage } from '@/components/modules/landing';
import { APIKeyDashboard } from '@/components/modules/apikey-dashboard';
import { navItemsFor, useAppStore } from '@/stores/app';
import { useApplySiteTitle } from '@/lib/site-title';
import { useTheme } from '@/provider/theme';
import { pageImports } from '@/lib/page-preload';

// 页面和顶栏操作共用 pageImports 中的懒加载模块。
const Home = lazy(() => pageImports.home().then((module) => ({ default: module.Home })));
const Market = lazy(() => pageImports.market().then((module) => ({ default: module.Market })));
const Playground = lazy(() => pageImports.playground().then((module) => ({ default: module.Playground })));
const Channel = lazy(() => pageImports.channel().then((module) => ({ default: module.Channel })));
const Accounts = lazy(() => pageImports.accounts().then((module) => ({ default: module.Accounts })));
const Plugins = lazy(() => pageImports.plugins().then((module) => ({ default: module.Plugins })));
const Group = lazy(() => pageImports.group().then((module) => ({ default: module.Group })));
const Model = lazy(() => pageImports.model().then((module) => ({ default: module.Model })));
const Ops = lazy(() => pageImports.ops());
const Share = lazy(() => pageImports.share());
const Wallet = lazy(() => pageImports.wallet());
const Withdrawals = lazy(() => pageImports.withdrawals());
const Billing = lazy(() => pageImports.billing());
const Apikey = lazy(() => pageImports.apikey());
const Log = lazy(() => pageImports.log().then((module) => ({ default: module.Log })));
const Notification = lazy(() => pageImports.notification().then((module) => ({ default: module.NotificationCenter })));
const Webhooks = lazy(() => pageImports.webhook().then((module) => ({ default: module.Webhooks })));
const Tickets = lazy(() => pageImports.tickets().then((module) => ({ default: module.Tickets })));
const Analytics = lazy(() => pageImports.analytics().then((module) => ({ default: module.AnalyticsPage })));
const Setting = lazy(() => pageImports.setting().then((module) => ({ default: module.Setting })));
const HomeActions = lazy(() => pageImports.home().then((module) => ({ default: module.HomeActions })));
const MarketActions = lazy(() => pageImports.market().then((module) => ({ default: module.MarketActions })));
const ChannelActions = lazy(() => pageImports.channel().then((module) => ({ default: module.ChannelActions })));
const GroupActions = lazy(() => pageImports.group().then((module) => ({ default: module.GroupActions })));
const ModelActions = lazy(() => pageImports.model().then((module) => ({ default: module.ModelActions })));

// InitialLoadingGate 在当前界面提交后淡出并移除 HTML 首屏加载动画。
function InitialLoadingGate({ children }: { children: ReactNode }) {
    useEffect(() => {
        const loader = document.getElementById('initial-loader');
        if (!loader || loader.dataset.state === 'hidden') return;

        loader.dataset.state = 'hidden';
        loader.classList.add('octo-hide');
        window.setTimeout(() => loader.remove(), 220);
    }, []);

    return children;
}

// GuestEntry 未登录访客入口: 默认落地页, 点 CTA 进登录表单。
// 抽成独立组件是为了让视图状态随登录态自然重置: 退出登录时本分支重新挂载, 直接回到落地页,
// 无需再用 effect 把状态写回 landing(那会多触发一轮渲染)。
function GuestEntry() {
    const [view, setView] = useState<'landing' | 'login'>(() => {
        if (typeof window !== 'undefined' && new URLSearchParams(window.location.search).get('ref')?.trim()) {
            return 'login';
        }
        return 'landing';
    });
    return view === 'landing'
        ? <LandingPage onEnter={() => setView('login')} />
        : <LoginForm onBack={() => setView('landing')} />;
}

// AppContainer 根据认证状态渲染登录页、API Key 页面或普通用户应用。
export function AppContainer() {
    const { isAuthenticated, isAPIKeyAuth, isLoading: authLoading, role } = useAuth();
    const queryClient = useQueryClient();
    const { theme } = useTheme();
    const reduceMotion = useReducedMotion();
    const usePageScale = !reduceMotion && theme !== 'white' && theme !== 'compact' && theme !== 'atelier';
    // 浏览器标题在登录页也要生效, 所以挂在最外层而不是 AppShell 里。
    useApplySiteTitle();
    const authMode = isAPIKeyAuth ? 'apikey' : 'user'; // authMode 区分两种认证模式各自需要的初始 API。
    const [readyMode, setReadyMode] = useState<string | null>(null); // readyMode 记录已完成初始请求的认证模式。
    const currentPage = useAppStore((state) => state.currentPage);
    const setCurrentPage = useAppStore((state) => state.setCurrentPage);
    // allowedPages 是当前角色可见的一级页面。持久化的页面可能已经失效
    // (例如用户管理/审计记录等已并入设置页二级菜单), 必须回落到首页, 否则会渲染出空白页。
    const allowedPages = useMemo(() => navItemsFor(role).map((item) => item.id), [role]);
    useEffect(() => {
        if (!allowedPages.includes(currentPage)) setCurrentPage('home');
    }, [allowedPages, currentPage, setCurrentPage]);
    // visibleItem 延迟提交页面切换，等待 lazy 模块在 Suspense 中准备完成。
    const visibleItem = useDeferredValue(allowedPages.includes(currentPage) ? currentPage : 'home');
    // 认证模式与已完成的模式不一致时仍需等待，避免退出登录后残留的完成标记让应用提前渲染。
    const apiReady = readyMode === authMode;

    useEffect(() => {
        if (authLoading || !isAuthenticated) return;

        let cancelled = false;

        const requests = isAPIKeyAuth
            ? [
                queryClient.fetchQuery(apiKeyDashboardStatsQueryOptions),
            ]
            : [
                queryClient.fetchQuery(apiKeyListQueryOptions),
                queryClient.fetchQuery(groupListQueryOptions),
                // 首页所需的统计由聚合适配器一条取回; 渠道配置与其余页面各自按需加载。
                queryClient.fetchQuery(statsHomeQueryOptions),
                // 全局模型价表与用户管理属管理后台数据, 仅管理员预取。
                ...(role === 'admin'
                    ? [queryClient.fetchQuery(modelListQueryOptions), queryClient.fetchQuery(userManageListQueryOptions)]
                    : []),
            ];

        void Promise.all(requests).then(() => {
            if (!cancelled) setReadyMode(authMode);
        }, () => {
            // 初始请求失败后仍进入应用，由各查询页面展示具体错误状态。
            if (!cancelled) setReadyMode(authMode);
        });

        return () => {
            cancelled = true;
            setReadyMode(null);
        };
    }, [authMode, authLoading, isAPIKeyAuth, isAuthenticated, queryClient, role]);

    if (authLoading) return null;

    // 未登录访客: 默认展示落地页, 从 CTA 进入登录表单; 退出登录同样先回到落地页。
    if (!isAuthenticated) {
        return (
            <InitialLoadingGate>
                <ErrorBoundary resetKey="guest" full>
                    <GuestEntry />
                </ErrorBoundary>
            </InitialLoadingGate>
        );
    }

    if (!apiReady) return null;

    // API Key 认证模式 - 显示 API Key Dashboard
    if (isAPIKeyAuth) {
        return (
            <InitialLoadingGate>
                <ErrorBoundary resetKey="apikey" full>
                    <APIKeyDashboard />
                </ErrorBoundary>
            </InitialLoadingGate>
        );
    }

    // 普通用户应用
    const Shell = theme === 'atelier' ? AtelierShell : AppShell;
    return (
        <Shell
            actions={
                <Suspense fallback={null}>
                    {visibleItem === 'home' && <HomeActions />}
                    {visibleItem === 'market' && <MarketActions />}
                    {visibleItem === 'channel' && <ChannelActions />}
                    {visibleItem === 'group' && <GroupActions />}
                    {visibleItem === 'model' && <ModelActions />}
                </Suspense>
            }
        >
            <Suspense fallback={null}>
                <InitialLoadingGate>
                    <AnimatePresence mode="sync">
                        <motion.div
                            key={visibleItem}
                            initial={reduceMotion ? false : { opacity: 0, ...(usePageScale && { scale: 0.8 }) }}
                            animate={{
                                opacity: 1,
                                ...(usePageScale && { scale: 1 }),
                                transition: {
                                    duration: reduceMotion ? 0 : usePageScale ? 0.5 : 0.2,
                                    ease: [0.16, 1, 0.3, 1],
                                    delay: usePageScale ? 0.1 : 0,
                                },
                            }}
                            exit={{
                                opacity: 0,
                                ...(usePageScale && { scale: 0.98 }),
                                transition: { duration: reduceMotion ? 0 : 0.25 },
                            }}
                            className="responsive-page absolute inset-0 min-h-0 overflow-x-hidden"
                        >
                            {/* 页面级错误边界: 单页渲染异常只废掉内容区, 导航与外壳仍然可用。 */}
                            <ErrorBoundary resetKey={visibleItem}>
                                {visibleItem === 'home' && <Home />}
                                {visibleItem === 'market' && <Market />}
                                {visibleItem === 'playground' && <Playground />}
                                {visibleItem === 'ops' && <Ops />}
                                {visibleItem === 'share' && <Share />}
                                {visibleItem === 'wallet' && <Wallet />}
                                {visibleItem === 'withdrawals' && <Withdrawals />}
                                {visibleItem === 'billing' && <Billing />}
                                {visibleItem === 'apikey' && <Apikey />}
                                {visibleItem === 'channel' && <Channel />}
                                {visibleItem === 'accounts' && <Accounts />}
                                {visibleItem === 'plugins' && <Plugins />}
                                {visibleItem === 'group' && <Group />}
                                {visibleItem === 'model' && <Model />}
                                {visibleItem === 'log' && <Log />}
                                {visibleItem === 'notification' && <Notification />}
                                {visibleItem === 'webhook' && <Webhooks />}
                                {visibleItem === 'tickets' && <Tickets />}
                                {visibleItem === 'analytics' && <Analytics />}
                                {visibleItem === 'setting' && <Setting />}
                            </ErrorBoundary>
                        </motion.div>
                    </AnimatePresence>
                </InitialLoadingGate>
            </Suspense>
            <CommandPalette />
        </Shell>
    );
}

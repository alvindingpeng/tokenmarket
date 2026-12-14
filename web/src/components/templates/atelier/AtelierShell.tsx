import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { LayoutGrid, Menu, PanelLeftClose, PanelLeftOpen, Search, X } from 'lucide-react';
import { useTranslations } from 'use-intl';
import Logo from '@/components/modules/logo';
import { LanguageSwitch } from '@/components/language-switch';
import { TemplateSwitch } from '@/components/template-switch';
import { NotificationBell } from '@/components/modules/notification/NotificationBell';
import { SiteBanners } from '@/components/site-banners';
import { BalanceLowBanner } from '@/components/balance-low-banner';
import { navItemsFor, useAppStore, type Page } from '@/stores/app';
import { useCommandPaletteStore } from '@/stores/command-palette';
import { useAuthStore } from '@/api/user';
import { preloadPage } from '@/lib/page-preload';
import { cn } from '@/lib/utils';

type NavGroupId = 'overview' | 'infrastructure' | 'billing' | 'operations';

const GROUP_PAGE_MAP: { id: NavGroupId; pages: Page[] }[] = [
    { id: 'overview', pages: ['home', 'market', 'playground', 'analytics'] },
    { id: 'infrastructure', pages: ['channel', 'accounts', 'plugins', 'group', 'model', 'ops', 'share'] },
    { id: 'billing', pages: ['wallet', 'withdrawals', 'billing', 'apikey'] },
    { id: 'operations', pages: ['log', 'notification', 'webhook', 'tickets', 'setting'] },
];

const QUICK_BAR_PRIORITY: Page[] = ['home', 'market', 'apikey', 'billing', 'wallet'];
const SIDEBAR_COLLAPSED_KEY = 'atelier-sidebar-collapsed';

// AtelierShell 「雅白画廊」独立布局壳:
// 桌面/平板采用可折叠分组侧栏 + 磨砂顶栏, 手机端采用底部快捷栏 + 抽屉全量导航。
// 内部包含两层容器包裹 children, 确保 AppContainer 中 absolute inset-0 的页面过渡层
// 严格贴合画廊内边距, 且与默认 AppShell 完全隔离互不干扰。
export function AtelierShell({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
    const currentPage = useAppStore((state) => state.currentPage);
    const setCurrentPage = useAppStore((state) => state.setCurrentPage);
    const tNav = useTranslations('navbar');
    const tAtelier = useTranslations('atelier');
    const reduceMotion = useReducedMotion();
    const role = useAuthStore((state) => state.role);
    const navItems = useMemo(() => navItemsFor(role), [role]);

    const [collapsed, setCollapsed] = useState<boolean>(() => {
        try {
            return localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === 'true';
        } catch {
            return false;
        }
    });
    const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

    const navGroups = useMemo(() => {
        const itemById = new Map(navItems.map((item) => [item.id, item]));
        const assigned = new Set<Page>();
        const groups = GROUP_PAGE_MAP.map((group) => {
            const items = group.pages
                .map((pageId) => {
                    const found = itemById.get(pageId);
                    if (found) assigned.add(pageId);
                    return found;
                })
                .filter((item): item is NonNullable<typeof item> => Boolean(item));
            return { id: group.id, items };
        });

        const unassigned = navItems.filter((item) => !assigned.has(item.id));
        if (unassigned.length > 0) {
            const opsGroup = groups.find((group) => group.id === 'operations');
            if (opsGroup) opsGroup.items.push(...unassigned);
        }

        return groups.filter((group) => group.items.length > 0);
    }, [navItems]);

    const activeGroup = useMemo(
        () => navGroups.find((group) => group.items.some((item) => item.id === currentPage)),
        [currentPage, navGroups],
    );

    const quickBarItems = useMemo(() => {
        const itemById = new Map(navItems.map((item) => [item.id, item]));
        const picked: typeof navItems = [];
        for (const pageId of QUICK_BAR_PRIORITY) {
            const found = itemById.get(pageId);
            if (found && picked.length < 4) picked.push(found);
        }
        for (const item of navItems) {
            if (picked.length >= 4) break;
            if (!picked.some((existing) => existing.id === item.id)) {
                picked.push(item);
            }
        }
        return picked;
    }, [navItems]);

    const toggleSidebar = () => {
        setCollapsed((prev) => {
            const next = !prev;
            try {
                localStorage.setItem(SIDEBAR_COLLAPSED_KEY, String(next));
            } catch {
                // ignore storage errors
            }
            return next;
        });
    };

    const handleSelectPage = (page: Page) => {
        preloadPage(page);
        setCurrentPage(page);
        setMobileMenuOpen(false);
    };

    useEffect(() => {
        if (!mobileMenuOpen) return;
        const onKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape') setMobileMenuOpen(false);
        };
        window.addEventListener('keydown', onKeyDown);
        return () => window.removeEventListener('keydown', onKeyDown);
    }, [mobileMenuOpen]);

    useEffect(() => {
        const mediaQuery = window.matchMedia('(min-width: 768px)');
        const handleChange = (event: MediaQueryListEvent) => {
            if (event.matches) setMobileMenuOpen(false);
        };
        mediaQuery.addEventListener('change', handleChange);
        return () => mediaQuery.removeEventListener('change', handleChange);
    }, []);

    return (
        <div className="atelier-shell console-shell flex h-dvh w-full overflow-hidden bg-background text-foreground">
            {/* 桌面与平板左侧分组导览栏 */}
            <aside
                aria-label="Main Navigation"
                className={cn(
                    'hidden md:flex shrink-0 flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground transition-[width] duration-200 ease-out',
                    collapsed ? 'w-[72px]' : 'w-64',
                )}
            >
                <div
                    className={cn(
                        'flex h-16 shrink-0 items-center border-b border-sidebar-border px-3.5',
                        collapsed ? 'justify-center' : 'justify-between gap-2',
                    )}
                >
                    <div className={cn('flex min-w-0 items-center gap-2.5', collapsed && 'hidden')}>
                        <div className="flex size-8 shrink-0 items-center justify-center rounded-xl border border-sidebar-border bg-card shadow-2xs">
                            <Logo size={20} />
                        </div>
                        <div className="min-w-0">
                            <p className="truncate text-sm font-semibold tracking-tight text-foreground">
                                Switchyard
                            </p>
                            <p className="truncate text-[10px] font-medium tracking-[0.08em] uppercase text-muted-foreground">
                                {tAtelier('templateLabel')}
                            </p>
                        </div>
                    </div>

                    <button
                        type="button"
                        onClick={toggleSidebar}
                        aria-label={collapsed ? tAtelier('expandSidebar') : tAtelier('collapseSidebar')}
                        title={collapsed ? tAtelier('expandSidebar') : tAtelier('collapseSidebar')}
                        className="inline-flex size-8 shrink-0 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-foreground"
                    >
                        {collapsed ? <PanelLeftOpen className="size-4" /> : <PanelLeftClose className="size-4" />}
                    </button>
                </div>

                <nav
                    aria-label="Primary"
                    className="atelier-sidebar-scroll flex-1 min-h-0 overflow-y-auto overflow-x-hidden px-2.5 py-3.5 space-y-5"
                >
                    {navGroups.map((group, groupIndex) => (
                        <div key={group.id} className="space-y-1">
                            {collapsed ? (
                                groupIndex > 0 && <div className="mx-2 my-2 border-t border-sidebar-border" />
                            ) : (
                                <p className="px-2.5 pb-1 text-[11px] font-medium tracking-[0.12em] uppercase text-muted-foreground/80">
                                    {tAtelier(`groups.${group.id}`)}
                                </p>
                            )}
                            {group.items.map((route) => {
                                const isActive = currentPage === route.id;
                                const label = tNav(route.id);
                                return (
                                    <button
                                        key={route.id}
                                        type="button"
                                        aria-label={label}
                                        aria-current={isActive ? 'page' : undefined}
                                        title={collapsed ? label : undefined}
                                        onMouseEnter={() => preloadPage(route.id)}
                                        onFocus={() => preloadPage(route.id)}
                                        onTouchStart={() => preloadPage(route.id)}
                                        onClick={() => handleSelectPage(route.id)}
                                        className={cn(
                                            'relative flex w-full items-center gap-2.5 rounded-xl px-2.5 py-2 text-[13px] transition-colors',
                                            collapsed && 'justify-center px-0 py-2.5',
                                            isActive
                                                ? 'bg-sidebar-accent font-semibold text-foreground'
                                                : 'font-medium text-sidebar-foreground/75 hover:bg-sidebar-accent/70 hover:text-foreground',
                                        )}
                                    >
                                        {isActive && (
                                            <span
                                                aria-hidden="true"
                                                className="absolute left-0 top-1.5 bottom-1.5 w-[3px] rounded-r-full bg-accent"
                                            />
                                        )}
                                        <route.icon
                                            className={cn(
                                                'size-[18px] shrink-0 transition-colors',
                                                isActive ? 'text-accent' : 'text-muted-foreground',
                                            )}
                                            strokeWidth={isActive ? 2.1 : 1.8}
                                        />
                                        {!collapsed && <span className="truncate">{label}</span>}
                                    </button>
                                );
                            })}
                        </div>
                    ))}
                </nav>

                <div className="shrink-0 border-t border-sidebar-border p-2.5">
                    <TemplateSwitch variant="sidebar" collapsed={collapsed} />
                </div>
            </aside>

            {/* 右侧工作台主区 */}
            <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
                <header className="atelier-header console-header flex h-14 shrink-0 items-center gap-2 border-b border-border/80 bg-card/85 px-3 backdrop-blur-md sm:gap-3 sm:px-5 md:h-16 lg:px-7">
                    <button
                        type="button"
                        onClick={() => setMobileMenuOpen(true)}
                        aria-label={tAtelier('openMenu')}
                        className="inline-flex size-9 shrink-0 items-center justify-center rounded-xl border border-border bg-background text-foreground transition-colors hover:bg-secondary md:hidden"
                    >
                        <Menu className="size-4" />
                    </button>

                    <div className="flex shrink-0 items-center md:hidden">
                        <Logo size={28} />
                    </div>

                    <div className="min-w-0 flex-1 overflow-hidden">
                        <AnimatePresence mode="wait">
                            <motion.div
                                key={currentPage}
                                initial={reduceMotion ? false : { opacity: 0, y: 4 }}
                                animate={{ opacity: 1, y: 0 }}
                                exit={reduceMotion ? undefined : { opacity: 0, y: -4 }}
                                transition={{ duration: reduceMotion ? 0 : 0.18 }}
                                className="flex min-w-0 items-center gap-2"
                            >
                                {activeGroup && (
                                    <span className="hidden shrink-0 items-center gap-2 text-xs font-medium text-muted-foreground lg:inline-flex">
                                        <span>{tAtelier(`groups.${activeGroup.id}`)}</span>
                                        <span className="text-border">/</span>
                                    </span>
                                )}
                                <h1 className="min-w-0 truncate text-lg font-semibold tracking-tight text-foreground sm:text-xl">
                                    {tNav(currentPage)}
                                </h1>
                            </motion.div>
                        </AnimatePresence>
                    </div>

                    <div className="hidden min-w-0 shrink-0 items-center gap-2 empty:hidden sm:flex">
                        {actions}
                    </div>

                    <div className="ml-auto flex shrink-0 items-center gap-1.5 sm:ml-0 sm:gap-2">
                        <button
                            type="button"
                            onClick={() => useCommandPaletteStore.getState().setOpen(true)}
                            aria-label="Command Palette"
                            className="inline-flex h-8 items-center gap-1.5 rounded-xl border border-border bg-background/80 px-2.5 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                        >
                            <Search className="size-3.5" />
                            <kbd className="hidden font-mono text-[10px] sm:inline-block">⌘K</kbd>
                        </button>
                        <NotificationBell />
                        <LanguageSwitch />
                        <TemplateSwitch variant="header" />
                    </div>
                </header>

                {/* 窄屏(<640px)页头操作独立行: 有操作按钮时才展示 */}
                <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-b border-border/70 bg-card/70 px-3 py-2 empty:hidden sm:hidden">
                    {actions}
                </div>

                {/* 站点横幅槽(公告 / 维护 / 余额不足) */}
                <div className="shrink-0 px-3 sm:px-5 lg:px-7 [&:has(>div>*)]:pt-3">
                    <div className="flex flex-col gap-2">
                        <SiteBanners className="flex flex-col gap-2" />
                        <BalanceLowBanner />
                    </div>
                </div>

                {/* 内容画廊工作区: 保留安全区底距避开移动端快捷栏 */}
                <main className="atelier-main console-main relative mb-[calc(env(safe-area-inset-bottom,0px)+4rem)] flex min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden md:mb-0">
                    <div className="relative h-full w-full px-3 py-3 sm:px-5 sm:py-4 lg:px-7 lg:py-5">
                        <div className="relative h-full w-full">
                            {children}
                        </div>
                    </div>
                </main>
            </div>

            {/* 移动端底部高频快捷栏 */}
            <nav
                aria-label="Mobile Quick Navigation"
                className="fixed inset-x-0 bottom-0 z-40 grid h-16 grid-flow-col auto-cols-fr border-t border-border/85 bg-card/95 backdrop-blur-lg pb-[env(safe-area-inset-bottom,0px)] md:hidden"
            >
                {quickBarItems.map((route) => {
                    const isActive = currentPage === route.id;
                    const label = tNav(route.id);
                    return (
                        <button
                            key={route.id}
                            type="button"
                            aria-current={isActive ? 'page' : undefined}
                            onTouchStart={() => preloadPage(route.id)}
                            onClick={() => handleSelectPage(route.id)}
                            className={cn(
                                'relative flex flex-col items-center justify-center gap-1 px-1 text-[11px] transition-colors',
                                isActive ? 'font-semibold text-foreground' : 'font-medium text-muted-foreground',
                            )}
                        >
                            {isActive && (
                                <span
                                    aria-hidden="true"
                                    className="absolute top-0 h-0.5 w-8 rounded-full bg-accent"
                                />
                            )}
                            <route.icon
                                className={cn('size-[18px]', isActive ? 'text-accent' : 'text-muted-foreground')}
                                strokeWidth={isActive ? 2.1 : 1.8}
                            />
                            <span className="max-w-full truncate">{label}</span>
                        </button>
                    );
                })}
                <button
                    type="button"
                    onClick={() => setMobileMenuOpen(true)}
                    aria-label={tAtelier('more')}
                    className={cn(
                        'relative flex flex-col items-center justify-center gap-1 px-1 text-[11px] font-medium transition-colors',
                        mobileMenuOpen ? 'text-foreground' : 'text-muted-foreground',
                    )}
                >
                    <LayoutGrid className="size-[18px]" strokeWidth={1.8} />
                    <span className="max-w-full truncate">{tAtelier('more')}</span>
                </button>
            </nav>

            {/* 移动端全量分组抽屉 */}
            {mobileMenuOpen && (
                <div className="fixed inset-0 z-50 flex md:hidden" role="dialog" aria-modal="true" aria-label="Navigation Drawer">
                    <div
                        className="fixed inset-0 bg-black/25 backdrop-blur-[2px]"
                        onClick={() => setMobileMenuOpen(false)}
                    />
                    <div className="relative z-10 flex h-full w-[82vw] max-w-80 flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground shadow-xl">
                        <div className="flex h-14 shrink-0 items-center justify-between border-b border-sidebar-border px-4">
                            <div className="flex items-center gap-2.5">
                                <div className="flex size-8 items-center justify-center rounded-xl border border-sidebar-border bg-card shadow-2xs">
                                    <Logo size={20} />
                                </div>
                                <div>
                                    <p className="text-sm font-semibold tracking-tight text-foreground">Switchyard</p>
                                    <p className="text-[10px] font-medium tracking-[0.08em] uppercase text-muted-foreground">
                                        {tAtelier('templateLabel')}
                                    </p>
                                </div>
                            </div>
                            <button
                                type="button"
                                onClick={() => setMobileMenuOpen(false)}
                                aria-label={tAtelier('closeMenu')}
                                className="inline-flex size-8 items-center justify-center rounded-lg text-muted-foreground hover:bg-sidebar-accent hover:text-foreground"
                            >
                                <X className="size-4" />
                            </button>
                        </div>

                        <div className="flex-1 overflow-y-auto px-3 py-4 space-y-5">
                            {navGroups.map((group) => (
                                <div key={group.id} className="space-y-1">
                                    <p className="px-2.5 pb-1 text-[11px] font-medium tracking-[0.12em] uppercase text-muted-foreground/80">
                                        {tAtelier(`groups.${group.id}`)}
                                    </p>
                                    {group.items.map((route) => {
                                        const isActive = currentPage === route.id;
                                        const label = tNav(route.id);
                                        return (
                                            <button
                                                key={route.id}
                                                type="button"
                                                aria-current={isActive ? 'page' : undefined}
                                                onTouchStart={() => preloadPage(route.id)}
                                                onClick={() => handleSelectPage(route.id)}
                                                className={cn(
                                                    'relative flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-sm transition-colors',
                                                    isActive
                                                        ? 'bg-sidebar-accent font-semibold text-foreground'
                                                        : 'font-medium text-sidebar-foreground/80 hover:bg-sidebar-accent/70 hover:text-foreground',
                                                )}
                                            >
                                                {isActive && (
                                                    <span
                                                        aria-hidden="true"
                                                        className="absolute left-0 top-2 bottom-2 w-[3px] rounded-r-full bg-accent"
                                                    />
                                                )}
                                                <route.icon
                                                    className={cn('size-[18px] shrink-0', isActive ? 'text-accent' : 'text-muted-foreground')}
                                                    strokeWidth={isActive ? 2.1 : 1.8}
                                                />
                                                <span className="truncate">{label}</span>
                                            </button>
                                        );
                                    })}
                                </div>
                            ))}
                        </div>

                        <div className="shrink-0 border-t border-sidebar-border p-3 pb-[calc(env(safe-area-inset-bottom,0px)+0.75rem)]">
                            <TemplateSwitch variant="sidebar" />
                        </div>
                    </div>
                </div>
            )}
        </div>
    );
}

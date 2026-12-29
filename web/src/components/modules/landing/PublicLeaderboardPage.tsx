import { useTranslations } from 'use-intl';
import { ArrowLeft, Trophy } from 'lucide-react';
import Logo from '@/components/modules/logo';
import { LanguageSwitch } from '@/components/language-switch';
import { LeaderboardView } from '@/components/modules/market/LeaderboardView';
import { Button } from '@/components/ui/button';
import { DEFAULT_SITE_NAME, useSiteConfig } from '@/api/site';

interface PublicLeaderboardPageProps {
    isAuthenticated: boolean;
    onBackHome: () => void;
    onEnterApp: () => void;
}

export function PublicLeaderboardPage({ isAuthenticated, onBackHome, onEnterApp }: PublicLeaderboardPageProps) {
    const t = useTranslations('landing');
    const siteConfig = useSiteConfig();
    const siteName = siteConfig.data?.site_name?.trim() || DEFAULT_SITE_NAME;

    return (
        <div className="flex min-h-screen flex-col bg-[#f7f8fa] text-slate-900 dark:bg-[#0b1220] dark:text-slate-100">
            <header className="sticky top-0 z-50 border-b border-slate-200/80 bg-[#f7f8fa]/85 backdrop-blur-xl dark:border-white/10 dark:bg-[#0b1220]/85">
                <div className="mx-auto flex min-h-16 max-w-7xl items-center justify-between gap-3 px-4 md:px-6">
                    <div className="flex items-center gap-3">
                        <a
                            href="/"
                            onClick={(e) => {
                                e.preventDefault();
                                onBackHome();
                            }}
                            className="flex items-center gap-2.5 text-slate-900 dark:text-white"
                        >
                            <span className="flex items-center justify-center rounded-lg bg-white p-0.5 shadow-xs ring-1 ring-slate-200/90 dark:bg-white/5 dark:ring-white/15">
                                <Logo size={28} />
                            </span>
                            <span className="text-base font-semibold tracking-tight">{siteName}</span>
                        </a>
                        <a
                            href="/"
                            onClick={(e) => {
                                e.preventDefault();
                                onBackHome();
                            }}
                            className="hidden items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-slate-600 transition-colors hover:bg-slate-200/60 hover:text-slate-900 dark:text-slate-300 dark:hover:bg-white/10 sm:inline-flex"
                        >
                            <ArrowLeft className="size-3.5" />
                            {t('leaderboardPage.backHome')}
                        </a>
                    </div>
                    <div className="flex items-center gap-2">
                        <a
                            href="/status"
                            className="hidden rounded-lg px-2.5 py-1.5 text-xs font-medium text-slate-600 hover:text-slate-900 dark:text-slate-300 sm:inline-flex"
                        >
                            {t('nav.status')}
                        </a>
                        <LanguageSwitch />
                        <Button size="sm" className="rounded-xl px-4 text-xs font-semibold" onClick={onEnterApp}>
                            {isAuthenticated ? t('leaderboardPage.openConsole') : t('hero.ctaPrimary')}
                        </Button>
                    </div>
                </div>
            </header>

            <main className="mx-auto flex w-full max-w-7xl flex-1 flex-col gap-5 px-4 py-8 md:px-6">
                <div className="flex flex-col gap-2 rounded-3xl border border-border bg-card p-6 shadow-xs sm:flex-row sm:items-center sm:justify-between">
                    <div className="space-y-1">
                        <div className="inline-flex items-center gap-2 rounded-full bg-amber-500/10 px-3 py-1 text-xs font-medium text-amber-700 dark:text-amber-300">
                            <Trophy className="size-3.5" />
                            {t('leaderboardPage.badge')}
                        </div>
                        <h1 className="text-2xl font-bold tracking-tight text-foreground">
                            {t('leaderboardPage.title')}
                        </h1>
                        <p className="max-w-2xl text-sm text-muted-foreground">
                            {t('leaderboardPage.subtitle')}
                        </p>
                    </div>
                    <Button className="rounded-xl" onClick={onEnterApp}>
                        {isAuthenticated ? t('leaderboardPage.openConsole') : t('leaderboardPage.getKey')}
                    </Button>
                </div>

                <div className="min-h-[520px] flex-1">
                    <LeaderboardView />
                </div>
            </main>
        </div>
    );
}

export default PublicLeaderboardPage;

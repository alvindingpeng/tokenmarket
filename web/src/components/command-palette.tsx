import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { AnimatePresence, motion } from 'motion/react';
import { ArrowRight, Globe, Palette, Search, Settings, Sparkles } from 'lucide-react';
import { useAuthStore } from '@/api/user';
import { useGroupList } from '@/api/group';
import { navItemsFor, useAppStore, type Page, type SettingSectionID } from '@/stores/app';
import { useCommandPaletteStore } from '@/stores/command-palette';
import { usePlaygroundStore } from '@/stores/playground';
import { useSettingStore, type Locale } from '@/stores/setting';
import { useTheme } from '@/provider/theme';
import { preloadPage } from '@/lib/page-preload';
import { sectionsFor } from '@/components/modules/setting/sections';
import { cn } from '@/lib/utils';

type PaletteEntry = {
    id: string;
    group: 'pages' | 'settings' | 'models' | 'actions';
    label: string;
    hint?: string;
    keywords: string;
    onSelect: () => void;
};

export function CommandPalette() {
    const open = useCommandPaletteStore((state) => state.open);
    const setOpen = useCommandPaletteStore((state) => state.setOpen);
    const toggle = useCommandPaletteStore((state) => state.toggle);

    const role = useAuthStore((state) => state.role);
    const setCurrentPage = useAppStore((state) => state.setCurrentPage);
    const setSettingSection = useAppStore((state) => state.setSettingSection);
    const setPreselectedModel = usePlaygroundStore((state) => state.setPreselectedModel);
    const { setLocale } = useSettingStore();
    const { setTheme } = useTheme();
    const { data: groups = [] } = useGroupList();

    const tCmd = useTranslations('commandPalette');
    const tNav = useTranslations('navbar');
    const tSet = useTranslations('setting');

    const [query, setQuery] = useState('');
    const [activeIndex, setActiveIndex] = useState(0);
    const inputRef = useRef<HTMLInputElement>(null);

    useEffect(() => {
        const onKeyDown = (event: KeyboardEvent) => {
            if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
                event.preventDefault();
                toggle();
            } else if (event.key === 'Escape' && useCommandPaletteStore.getState().open) {
                event.preventDefault();
                setOpen(false);
            }
        };
        window.addEventListener('keydown', onKeyDown);
        return () => window.removeEventListener('keydown', onKeyDown);
    }, [setOpen, toggle]);

    useEffect(() => {
        if (!open) return;
        setQuery('');
        setActiveIndex(0);
        const timer = window.setTimeout(() => inputRef.current?.focus(), 20);
        return () => window.clearTimeout(timer);
    }, [open]);

    const entries = useMemo<PaletteEntry[]>(() => {
        const items: PaletteEntry[] = [];

        for (const nav of navItemsFor(role)) {
            const label = tNav(nav.id);
            items.push({
                id: `page:${nav.id}`,
                group: 'pages',
                label,
                hint: nav.label,
                keywords: `${nav.id} ${nav.label} ${label}`.toLowerCase(),
                onSelect: () => {
                    preloadPage(nav.id as Page);
                    setCurrentPage(nav.id as Page);
                    setOpen(false);
                },
            });
        }

        for (const section of sectionsFor(role)) {
            const label = tSet(`sections.${section.id}`);
            items.push({
                id: `setting:${section.id}`,
                group: 'settings',
                label,
                hint: tNav('setting'),
                keywords: `setting ${section.id} ${label}`.toLowerCase(),
                onSelect: () => {
                    preloadPage('setting');
                    setSettingSection(section.id as SettingSectionID);
                    setCurrentPage('setting');
                    setOpen(false);
                },
            });
        }

        const seenModels = new Set<string>();
        for (const group of groups) {
            if (!group.name || seenModels.has(group.name)) continue;
            seenModels.add(group.name);
            items.push({
                id: `model:${group.name}`,
                group: 'models',
                label: group.name,
                hint: tCmd('openInPlayground'),
                keywords: `model playground ${group.name}`.toLowerCase(),
                onSelect: () => {
                    setPreselectedModel(group.name);
                    preloadPage('playground');
                    setCurrentPage('playground');
                    setOpen(false);
                },
            });
        }

        const themeActions: { id: string; label: string }[] = [
            { id: 'atelier', label: tCmd('themes.atelier') },
            { id: 'white', label: tCmd('themes.white') },
            { id: 'light', label: tCmd('themes.light') },
            { id: 'dark', label: tCmd('themes.dark') },
        ];
        for (const themeOption of themeActions) {
            items.push({
                id: `action:theme:${themeOption.id}`,
                group: 'actions',
                label: themeOption.label,
                hint: tCmd('switchTheme'),
                keywords: `theme appearance ${themeOption.id} ${themeOption.label}`.toLowerCase(),
                onSelect: () => {
                    setTheme(themeOption.id);
                    setOpen(false);
                },
            });
        }

        const localeActions: { id: Locale; label: string }[] = [
            { id: 'zh_hans', label: '简体中文' },
            { id: 'zh_hant', label: '繁體中文' },
            { id: 'en', label: 'English' },
        ];
        for (const loc of localeActions) {
            items.push({
                id: `action:locale:${loc.id}`,
                group: 'actions',
                label: loc.label,
                hint: tCmd('switchLanguage'),
                keywords: `language locale ${loc.id} ${loc.label}`.toLowerCase(),
                onSelect: () => {
                    setLocale(loc.id);
                    setOpen(false);
                },
            });
        }

        return items;
    }, [groups, role, setCurrentPage, setLocale, setOpen, setPreselectedModel, setSettingSection, setTheme, tCmd, tNav, tSet]);

    const filtered = useMemo(() => {
        const needle = query.trim().toLowerCase();
        if (!needle) return entries.slice(0, 24);
        return entries.filter((entry) => entry.keywords.includes(needle) || entry.label.toLowerCase().includes(needle)).slice(0, 24);
    }, [entries, query]);

    useEffect(() => {
        setActiveIndex((idx) => (filtered.length === 0 ? 0 : Math.min(idx, filtered.length - 1)));
    }, [filtered.length]);

    const handleKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
        if (event.key === 'ArrowDown') {
            event.preventDefault();
            if (filtered.length > 0) setActiveIndex((prev) => (prev + 1) % filtered.length);
        } else if (event.key === 'ArrowUp') {
            event.preventDefault();
            if (filtered.length > 0) setActiveIndex((prev) => (prev - 1 + filtered.length) % filtered.length);
        } else if (event.key === 'Enter' && filtered[activeIndex]) {
            event.preventDefault();
            filtered[activeIndex].onSelect();
        }
    };

    const groupIcon = (group: PaletteEntry['group']) => {
        switch (group) {
            case 'pages':
                return <ArrowRight className="size-3.5 text-primary" />;
            case 'settings':
                return <Settings className="size-3.5 text-muted-foreground" />;
            case 'models':
                return <Sparkles className="size-3.5 text-amber-500" />;
            case 'actions':
                return query.includes('lang') ? <Globe className="size-3.5 text-sky-500" /> : <Palette className="size-3.5 text-emerald-500" />;
        }
    };

    return (
        <AnimatePresence>
            {open && (
                <motion.div
                    initial={{ opacity: 0 }}
                    animate={{ opacity: 1 }}
                    exit={{ opacity: 0 }}
                    transition={{ duration: 0.14 }}
                    className="fixed inset-0 z-[100] flex items-start justify-center bg-black/45 px-4 pt-[12vh] backdrop-blur-xs"
                    onClick={() => setOpen(false)}
                >
                    <motion.div
                        initial={{ opacity: 0, scale: 0.97, y: -6 }}
                        animate={{ opacity: 1, scale: 1, y: 0 }}
                        exit={{ opacity: 0, scale: 0.97, y: -6 }}
                        transition={{ duration: 0.14 }}
                        onClick={(event) => event.stopPropagation()}
                        role="dialog"
                        aria-modal="true"
                        aria-label={tCmd('title')}
                        className="w-full max-w-xl overflow-hidden rounded-2xl border border-border bg-card text-card-foreground shadow-2xl"
                    >
                        <div className="flex items-center gap-2.5 border-b border-border px-4 py-3">
                            <Search className="size-4 shrink-0 text-muted-foreground" />
                            <input
                                ref={inputRef}
                                type="text"
                                value={query}
                                onChange={(event) => {
                                    setQuery(event.target.value);
                                    setActiveIndex(0);
                                }}
                                onKeyDown={handleKeyDown}
                                placeholder={tCmd('placeholder')}
                                className="flex-1 bg-transparent text-sm text-foreground outline-hidden placeholder:text-muted-foreground"
                            />
                            <kbd className="hidden rounded-md border border-border bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground sm:inline-block">
                                ESC
                            </kbd>
                        </div>

                        <div className="max-h-[56vh] overflow-y-auto p-2">
                            {filtered.length === 0 ? (
                                <p className="px-3 py-8 text-center text-xs text-muted-foreground">{tCmd('empty')}</p>
                            ) : (
                                filtered.map((entry, idx) => {
                                    const active = idx === activeIndex;
                                    return (
                                        <button
                                            key={entry.id}
                                            type="button"
                                            onMouseEnter={() => setActiveIndex(idx)}
                                            onClick={() => entry.onSelect()}
                                            className={cn(
                                                'flex w-full items-center justify-between gap-3 rounded-xl px-3 py-2 text-left text-sm transition-colors',
                                                active ? 'bg-accent text-accent-foreground' : 'text-foreground hover:bg-muted/60',
                                            )}
                                        >
                                            <span className="flex min-w-0 items-center gap-2.5">
                                                {groupIcon(entry.group)}
                                                <span className="truncate font-medium">{entry.label}</span>
                                            </span>
                                            <span className="shrink-0 text-xs text-muted-foreground">
                                                {tCmd(`groups.${entry.group}`)}
                                                {entry.hint ? ` · ${entry.hint}` : ''}
                                            </span>
                                        </button>
                                    );
                                })
                            )}
                        </div>

                        <div className="flex items-center justify-between border-t border-border/70 bg-muted/30 px-4 py-2 text-[11px] text-muted-foreground">
                            <span>{tCmd('footerHint')}</span>
                            <span className="font-mono">⌘K / Ctrl+K</span>
                        </div>
                    </motion.div>
                </motion.div>
            )}
        </AnimatePresence>
    );
}

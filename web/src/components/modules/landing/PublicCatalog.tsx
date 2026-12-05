import { useMemo, useState } from 'react';
import { useTranslations } from 'use-intl';
import { motion } from 'motion/react';
import { ArrowUpRight, Search, Store } from 'lucide-react';
import { usePublicMarketModels, type PublicMarketModel } from '@/api/public-market';
import { getBrandIcon } from '@/lib/model-icons';
import { formatPlainMoney } from '@/lib/money';
import { formatLatency } from '@/lib/format';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';

type SortKey = 'price' | 'name' | 'latency';

function PublicModelPrice({ model, t }: { model: PublicMarketModel; t: ReturnType<typeof useTranslations<'landing'>> }) {
    if (model.unpriced) {
        return <span className="text-slate-400 dark:text-slate-500">{t('catalog.unpriced')}</span>;
    }
    if (model.min_per_call_price !== undefined && model.min_per_call_price > 0) {
        const unitLabel = model.price_unit === 'second'
            ? t('catalog.perSecond')
            : model.price_unit === 'video'
                ? t('catalog.perVideo')
                : t('catalog.perImage');
        return (
            <span className="font-mono font-medium text-slate-900 dark:text-slate-100 tabular-nums">
                ${formatPlainMoney(model.min_per_call_price)} <span className="text-[11px] text-slate-500">{unitLabel}</span>
            </span>
        );
    }
    return (
        <span className="font-mono text-xs font-medium text-slate-900 dark:text-slate-100 tabular-nums">
            ${formatPlainMoney(model.min_input_price ?? 0)} / ${formatPlainMoney(model.min_output_price ?? 0)}
            <span className="ml-1 text-[11px] font-normal text-slate-500">{t('catalog.perMillion')}</span>
        </span>
    );
}

export function PublicCatalog({ onEnter }: { onEnter: () => void }) {
    const t = useTranslations('landing');
    const tMarket = useTranslations('market');
    const { data, isLoading, isError } = usePublicMarketModels();
    const [search, setSearch] = useState('');
    const [brandFilter, setBrandFilter] = useState('all');
    const [sortBy, setSortBy] = useState<SortKey>('price');
    const [showAll, setShowAll] = useState(false);

    const brands = data?.brands ?? [];

    const filteredModels = useMemo(() => {
        const list = (data?.models ?? []).filter((m) => {
            if (brandFilter !== 'all' && m.brand !== brandFilter) return false;
            if (search.trim() && !m.name.toLowerCase().includes(search.trim().toLowerCase())) return false;
            return true;
        });

        const sorted = [...list];
        if (sortBy === 'price') {
            sorted.sort((a, b) => {
                if (a.unpriced !== b.unpriced) return a.unpriced ? 1 : -1;
                const pa = a.min_per_call_price ?? (((a.min_input_price ?? 0) + (a.min_output_price ?? 0)) / 2);
                const pb = b.min_per_call_price ?? (((b.min_input_price ?? 0) + (b.min_output_price ?? 0)) / 2);
                if (pa !== pb) return pa - pb;
                return a.name.localeCompare(b.name);
            });
        } else if (sortBy === 'latency') {
            sorted.sort((a, b) => {
                const ha = Boolean(a.wait_ms && a.wait_ms > 0);
                const hb = Boolean(b.wait_ms && b.wait_ms > 0);
                if (ha !== hb) return ha ? -1 : 1;
                if (ha && hb && a.wait_ms !== b.wait_ms) return (a.wait_ms ?? 0) - (b.wait_ms ?? 0);
                return a.name.localeCompare(b.name);
            });
        } else {
            sorted.sort((a, b) => a.name.localeCompare(b.name));
        }
        return sorted;
    }, [brandFilter, data?.models, search, sortBy]);

    if (isError || (!isLoading && (data?.models.length ?? 0) === 0)) {
        return null;
    }

    const visibleModels = showAll ? filteredModels : filteredModels.slice(0, 18);

    return (
        <section id="models" className="scroll-mt-16 border-t border-slate-200/80 bg-[#f7f8fa] dark:border-white/10 dark:bg-[#090f1d]">
            <div className="mx-auto max-w-6xl px-4 py-16 md:px-6 md:py-22">
                <motion.div
                    initial={{ opacity: 0, y: 14 }}
                    whileInView={{ opacity: 1, y: 0 }}
                    viewport={{ once: true, amount: 0.15 }}
                    transition={{ duration: 0.4 }}
                    className="flex flex-col justify-between gap-4 md:flex-row md:items-end"
                >
                    <div className="max-w-2xl">
                        <div className="inline-flex items-center gap-1.5 rounded-full border border-[#315fbd]/20 bg-[#eef4ff] px-3 py-1 text-xs font-medium text-[#315fbd] dark:border-cyan-400/20 dark:bg-cyan-400/10 dark:text-cyan-200">
                            <Store className="size-3.5" />
                            {t('catalog.badge')}
                        </div>
                        <h2 className="mt-3 text-2xl font-semibold tracking-tight text-slate-950 dark:text-white md:text-3xl">
                            {t('catalog.title')}
                        </h2>
                        <p className="mt-2 text-sm leading-relaxed text-slate-600 dark:text-slate-300 md:text-base">
                            {t('catalog.subtitle')}
                        </p>
                    </div>
                    <Button
                        size="sm"
                        className="self-start rounded-lg bg-[#315fbd] text-white hover:bg-[#274ea1] md:self-auto"
                        onClick={onEnter}
                    >
                        {t('catalog.cta')}
                        <ArrowUpRight className="size-4" />
                    </Button>
                </motion.div>

                <div className="mt-6 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                    <div className="relative flex-1 sm:max-w-xs">
                        <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-slate-400" />
                        <Input
                            value={search}
                            onChange={(e) => setSearch(e.target.value)}
                            placeholder={t('catalog.searchPlaceholder')}
                            className="h-9 rounded-xl border-slate-200 bg-white pl-9 text-sm dark:border-white/10 dark:bg-white/5"
                        />
                    </div>
                    <div className="flex items-center gap-1.5">
                        {(['price', 'latency', 'name'] as const).map((key) => (
                            <button
                                key={key}
                                type="button"
                                onClick={() => setSortBy(key)}
                                className={cn(
                                    'rounded-lg px-3 py-1.5 text-xs font-medium transition-colors',
                                    sortBy === key
                                        ? 'bg-[#315fbd] text-white'
                                        : 'bg-white text-slate-600 ring-1 ring-slate-200 hover:text-slate-900 dark:bg-white/5 dark:text-slate-300 dark:ring-white/10',
                                )}
                            >
                                {t(`catalog.sort.${key}`)}
                            </button>
                        ))}
                    </div>
                </div>

                {brands.length > 0 && (
                    <div className="mt-3 flex flex-wrap items-center gap-1.5">
                        <button
                            type="button"
                            onClick={() => setBrandFilter('all')}
                            className={cn(
                                'rounded-full px-3 py-1 text-xs font-medium transition-colors',
                                brandFilter === 'all'
                                    ? 'bg-slate-900 text-white dark:bg-white dark:text-slate-950'
                                    : 'bg-white text-slate-600 ring-1 ring-slate-200 hover:text-slate-900 dark:bg-white/5 dark:text-slate-300 dark:ring-white/10',
                            )}
                        >
                            {t('catalog.allBrands')}
                        </button>
                        {brands.map((brand) => (
                            <button
                                key={brand}
                                type="button"
                                onClick={() => setBrandFilter(brand)}
                                className={cn(
                                    'rounded-full px-3 py-1 text-xs font-medium transition-colors',
                                    brandFilter === brand
                                        ? 'bg-slate-900 text-white dark:bg-white dark:text-slate-950'
                                        : 'bg-white text-slate-600 ring-1 ring-slate-200 hover:text-slate-900 dark:bg-white/5 dark:text-slate-300 dark:ring-white/10',
                                )}
                            >
                                {tMarket.has(`brand.${brand}`) ? tMarket(`brand.${brand}`) : brand}
                            </button>
                        ))}
                    </div>
                )}

                {isLoading ? (
                    <div className="mt-6 grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
                        {Array.from({ length: 6 }).map((_, idx) => (
                            <div
                                key={idx}
                                className="h-28 animate-pulse rounded-2xl border border-slate-200/80 bg-white/70 dark:border-white/10 dark:bg-white/5"
                            />
                        ))}
                    </div>
                ) : (
                    <>
                        <div className="mt-6 grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
                            {visibleModels.map((model) => {
                                const { Icon, className, color } = getBrandIcon(model.brand);
                                return (
                                    <div
                                        key={model.name}
                                        className="flex flex-col justify-between gap-3 rounded-2xl border border-slate-200/90 bg-white p-4 shadow-2xs transition-shadow hover:shadow-md dark:border-white/10 dark:bg-[#0f172a]/85"
                                    >
                                        <div className="flex items-start justify-between gap-2">
                                            <div className="flex min-w-0 items-center gap-2.5">
                                                <Icon aria-hidden="true" className={className} color={color} width={28} height={28} />
                                                <div className="min-w-0">
                                                    <div className="truncate text-sm font-semibold text-slate-950 dark:text-white">
                                                        {model.name}
                                                    </div>
                                                    <div className="text-[11px] text-slate-500 dark:text-slate-400">
                                                        {tMarket.has(`brand.${model.brand}`) ? tMarket(`brand.${model.brand}`) : model.brand} · {t('catalog.channels', { count: model.available_count })}
                                                    </div>
                                                </div>
                                            </div>
                                            <span
                                                className={cn(
                                                    'shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium',
                                                    model.available
                                                        ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                                                        : 'bg-slate-200 text-slate-600 dark:bg-white/10 dark:text-slate-400',
                                                )}
                                            >
                                                {model.available ? t('catalog.available') : t('catalog.unavailable')}
                                            </span>
                                        </div>

                                        <div className="flex items-center justify-between gap-2 border-t border-slate-100 pt-2.5 text-xs dark:border-white/10">
                                            <PublicModelPrice model={model} t={t} />
                                            {model.wait_ms && model.wait_ms > 0 ? (
                                                <span className="text-[11px] text-slate-500 tabular-nums">
                                                    {formatLatency(model.wait_ms)}
                                                </span>
                                            ) : null}
                                        </div>
                                    </div>
                                );
                            })}
                        </div>

                        {filteredModels.length > 18 && (
                            <div className="mt-6 text-center">
                                <Button
                                    variant="outline"
                                    size="sm"
                                    className="rounded-xl"
                                    onClick={() => setShowAll((prev) => !prev)}
                                >
                                    {showAll
                                        ? t('catalog.showLess')
                                        : t('catalog.showMore', { count: filteredModels.length - 18 })}
                                </Button>
                            </div>
                        )}
                    </>
                )}
            </div>
        </section>
    );
}

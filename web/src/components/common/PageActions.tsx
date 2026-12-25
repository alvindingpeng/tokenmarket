import { useRef, useState, type ReactNode } from 'react';
import { create } from 'zustand';
import { persist } from 'zustand/middleware';
import type { LucideIcon } from 'lucide-react';
import { LayoutGrid, List, Plus, Search, SlidersHorizontal, X } from 'lucide-react';
import { useTranslations } from 'use-intl';
import {
    MorphingDialog,
    MorphingDialogContainer,
    MorphingDialogContent,
    MorphingDialogTrigger,
} from '@/components/ui/morphing-dialog';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { buttonVariants } from '@/components/ui/button';
import { cn } from '@/lib/utils';

interface PageActionOption {
    value: string; // 操作选项的稳定标识。
    label: string; // 操作选项显示的文案。
    icon?: LucideIcon; // 操作选项左侧的可选图标。
}

type PageActionPage = 'channel' | 'group' | 'model' | 'market';
type PageActionLayout = 'grid' | 'list';
type PageActionSortOrder = 'asc' | 'desc';
type ChannelFilter = 'all' | 'enabled' | 'disabled' | 'broken';
type GroupFilter = 'all' | 'with-members' | 'empty' | 'unhealthy';
type ModelFilter = 'all' | 'priced' | 'free';
// 广场的排序维度: 每个维度自带唯一最优方向, 故这里只有"按什么排", 没有正序/倒序。
type MarketSortBy = 'price' | 'success' | 'latency' | 'name';
// 广场的形态筛选: 空串表示不限。
type MarketKind = '' | 'text' | 'image' | 'video';

interface PageActionsState {
    searchTerms: Partial<Record<PageActionPage, string>>; // 各列表页面当前的搜索内容。
    layouts: Partial<Record<PageActionPage, PageActionLayout>>; // 各列表页面选中的布局。
    sortOrders: Partial<Record<PageActionPage, PageActionSortOrder>>; // 各列表页面的排序方向。
    channelFilter: ChannelFilter; // 渠道页面的筛选条件。
    groupFilter: GroupFilter; // 分组页面的筛选条件。
    modelFilter: ModelFilter; // 模型页面的筛选条件。
    marketSortBy: MarketSortBy; // 广场的排序维度(方向由维度自带, 不另设开关)。
    marketKind: MarketKind; // 广场的形态筛选。
    marketBrands: string[]; // 广场的品牌多选; 空数组表示不限。
    setSearchTerm: (page: PageActionPage, value: string) => void; // 更新指定页面的搜索内容。
    setLayout: (page: PageActionPage, value: PageActionLayout) => void; // 更新指定页面的布局。
    setSort: (page: PageActionPage, order: PageActionSortOrder) => void; // 更新指定页面的排序方向。
    setChannelFilter: (value: ChannelFilter) => void; // 更新渠道筛选条件。
    setGroupFilter: (value: GroupFilter) => void; // 更新分组筛选条件。
    setModelFilter: (value: ModelFilter) => void; // 更新模型筛选条件。
    setMarketSortBy: (value: MarketSortBy) => void; // 更新广场排序维度。
    setMarketKind: (value: MarketKind) => void; // 更新广场形态筛选。
    toggleMarketBrand: (brand: string) => void; // 切换某个品牌的选中态。
    clearMarketBrands: () => void; // 清空品牌多选。
}

// usePageActionsStore 保存稳定顶栏与页面正文共享的视图选项。
export const usePageActionsStore = create<PageActionsState>()(
    persist(
        (set) => ({
            searchTerms: {},
            layouts: {},
            sortOrders: {},
            channelFilter: 'all',
            groupFilter: 'all',
            modelFilter: 'all',
            marketSortBy: 'success',
            marketKind: '',
            marketBrands: [],
            setSearchTerm: (page, value) => set((state) => ({
                searchTerms: { ...state.searchTerms, [page]: value },
            })),
            setLayout: (page, value) => set((state) => ({
                layouts: { ...state.layouts, [page]: value },
            })),
            setSort: (page, order) => set((state) => ({
                sortOrders: { ...state.sortOrders, [page]: order },
            })),
            setChannelFilter: (value) => set({ channelFilter: value }),
            setGroupFilter: (value) => set({ groupFilter: value }),
            setModelFilter: (value) => set({ modelFilter: value }),
            setMarketSortBy: (value) => set({ marketSortBy: value }),
            setMarketKind: (value) => set({ marketKind: value }),
            toggleMarketBrand: (brand) => set((state) => ({
                marketBrands: state.marketBrands.includes(brand)
                    ? state.marketBrands.filter((item) => item !== brand)
                    : [...state.marketBrands, brand],
            })),
            clearMarketBrands: () => set({ marketBrands: [] }),
        }),
        {
            name: 'page-actions-storage',
            partialize: (state) => ({
                layouts: state.layouts,
                sortOrders: state.sortOrders,
                channelFilter: state.channelFilter,
                groupFilter: state.groupFilter,
                modelFilter: state.modelFilter,
                marketSortBy: state.marketSortBy,
                marketKind: state.marketKind,
                marketBrands: state.marketBrands,
            }),
        }
    )
);

interface PageActionsProps {
    searchTerm: string; // 当前页面的搜索内容。
    onSearchTermChange: (value: string) => void; // 更新当前页面的搜索内容。
    layout?: PageActionLayout; // 当前页面可选的布局模式。
    onLayoutChange?: (value: PageActionLayout) => void; // 更新当前页面的布局模式。
    sortOptions: PageActionOption[]; // 当前页面支持的排序选项。
    sortValue: string; // 当前页面选中的排序标识。
    onSortChange: (value: string) => void; // 更新当前页面的排序方式。
    filterOptions: PageActionOption[]; // 当前页面支持的筛选选项。
    filterValue: string; // 当前页面选中的筛选标识。
    onFilterChange: (value: string) => void; // 更新当前页面的筛选条件。
    extraFilter?: ReactNode; // 单选筛选表达不了的多选条件(广场的品牌多选), 渲染在筛选组之后。
    hideCreate?: boolean; // 只读页面(模型广场)没有创建入口, 隐藏加号而不是渲染一个点不开的按钮。
    children: ReactNode; // 当前页面提供的创建表单内容。
}

// PageActions 渲染不感知具体页面的搜索、视图选项和创建入口。
export function PageActions({
    searchTerm,
    onSearchTermChange,
    layout,
    onLayoutChange,
    sortOptions,
    sortValue,
    onSortChange,
    filterOptions,
    filterValue,
    onFilterChange,
    extraFilter,
    hideCreate = false,
    children,
}: PageActionsProps) {
    const t = useTranslations('toolbar');
    const [searchExpanded, setSearchExpanded] = useState(false);
    const searchInputRef = useRef<HTMLInputElement>(null);

    return (
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-1 sm:flex-nowrap sm:gap-2">
            {/* 搜索按钮/展开框 */}
            <div className={cn('relative h-9 w-9 shrink-0', searchExpanded && 'max-sm:w-39')}>
                <div
                    className={cn(
                        'absolute right-0 top-0 flex h-9 items-center gap-2 overflow-hidden rounded-xl border transition-[width,padding,border-color] duration-200 ease-linear',
                        searchExpanded ? 'w-39 border-border px-3' : 'w-9 border-transparent px-0',
                    )}
                >
                    <button
                        type="button"
                        aria-label={t('search')}
                        aria-expanded={searchExpanded}
                        onClick={() => {
                            if (searchExpanded) return;
                            setSearchExpanded(true);
                            window.requestAnimationFrame(() => searchInputRef.current?.focus());
                        }}
                        className={cn(
                            'flex h-full shrink-0 items-center justify-center text-muted-foreground transition-[width,color] duration-200 ease-linear hover:text-foreground',
                            searchExpanded ? 'w-4 cursor-default' : 'w-9',
                        )}
                    >
                        <Search className="size-4" />
                    </button>
                    <input
                        ref={searchInputRef}
                        type="text"
                        aria-label={t('search')}
                        value={searchTerm}
                        onChange={(event) => onSearchTermChange(event.target.value)}
                        tabIndex={searchExpanded ? 0 : -1}
                        className="h-full w-20 shrink-0 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
                    />
                    <button
                        type="button"
                        tabIndex={searchExpanded ? 0 : -1}
                        onClick={() => {
                            onSearchTermChange('');
                            setSearchExpanded(false);
                        }}
                        className="flex size-7 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors hover:text-foreground"
                    >
                        <X className="size-3.5" />
                    </button>
                </div>
            </div>

            <Popover>
                <PopoverTrigger asChild>
                    <button
                        type="button"
                        aria-label={t('popover.ariaLabel')}
                        className={buttonVariants({
                            variant: 'ghost',
                            size: 'icon',
                            className: 'rounded-xl transition-none hover:bg-transparent text-muted-foreground hover:text-foreground',
                        })}
                    >
                        <SlidersHorizontal className="size-4 transition-colors duration-300" />
                    </button>
                </PopoverTrigger>
                <PopoverContent
                    align="center"
                    side="bottom"
                    sideOffset={8}
                    className="w-64 rounded-2xl border border-border/60 bg-card p-3 shadow-xl"
                >
                    <div className="grid gap-3">
                        {layout !== undefined && onLayoutChange && (
                            <div className="grid gap-2">
                                <p className="text-xs font-medium text-muted-foreground">{t('popover.layout')}</p>
                                <div className="grid grid-cols-2 gap-2">
                                    <button
                                        type="button"
                                        onClick={() => onLayoutChange('grid')}
                                        className={cn(
                                            'inline-flex h-8 items-center justify-center gap-1.5 rounded-lg border text-xs font-medium transition-colors',
                                            layout === 'grid'
                                                ? 'border-primary/30 bg-primary text-primary-foreground'
                                                : 'border-border bg-muted/20 text-foreground hover:bg-muted/30'
                                        )}
                                    >
                                        <LayoutGrid className="size-3.5" />
                                        {t('popover.grid')}
                                    </button>
                                    <button
                                        type="button"
                                        onClick={() => onLayoutChange('list')}
                                        className={cn(
                                            'inline-flex h-8 items-center justify-center gap-1.5 rounded-lg border text-xs font-medium transition-colors',
                                            layout === 'list'
                                                ? 'border-primary/30 bg-primary text-primary-foreground'
                                                : 'border-border bg-muted/20 text-foreground hover:bg-muted/30'
                                        )}
                                    >
                                        <List className="size-3.5" />
                                        {t('popover.list')}
                                    </button>
                                </div>
                            </div>
                        )}

                        <div className="grid gap-2">
                            <p className="text-xs font-medium text-muted-foreground">{t('popover.sort')}</p>
                            <div className="grid grid-cols-2 gap-2">
                                {sortOptions.map((option) => {
                                    const Icon = option.icon;
                                    return (
                                        <button
                                            key={option.value}
                                            type="button"
                                            onClick={() => onSortChange(option.value)}
                                            className={cn(
                                                'inline-flex h-8 items-center justify-center gap-1.5 rounded-lg border text-xs font-medium transition-colors',
                                                sortValue === option.value
                                                    ? 'border-primary/30 bg-primary text-primary-foreground'
                                                    : 'border-border bg-muted/20 text-foreground hover:bg-muted/30'
                                            )}
                                        >
                                            {Icon && <Icon className="size-3.5" />}
                                            {option.label}
                                        </button>
                                    );
                                })}
                            </div>
                        </div>

                        <div className="grid gap-2">
                            <p className="text-xs font-medium text-muted-foreground">{t('popover.filter.title')}</p>
                            <div className="grid gap-2">
                                {filterOptions.map((option) => (
                                    <button
                                        key={option.value}
                                        type="button"
                                        onClick={() => onFilterChange(option.value)}
                                        className={cn(
                                            'h-8 rounded-lg border px-2 text-left text-xs font-medium transition-colors',
                                            filterValue === option.value
                                                ? 'border-primary/30 bg-primary text-primary-foreground'
                                                : 'border-border bg-muted/20 text-foreground hover:bg-muted/30'
                                        )}
                                    >
                                        {option.label}
                                    </button>
                                ))}
                            </div>
                        </div>

                        {extraFilter}
                    </div>
                </PopoverContent>
            </Popover>

            {/* 创建按钮: 只读页面不渲染, 免得用户点开一个空弹层。 */}
            {!hideCreate && (
            <MorphingDialog>
                <MorphingDialogTrigger className={buttonVariants({ variant: 'ghost', size: 'icon', className: 'rounded-xl transition-none hover:bg-transparent text-muted-foreground hover:text-foreground' })}>
                    <Plus className="size-4 transition-colors duration-300" />
                </MorphingDialogTrigger>
                <MorphingDialogContainer>
                    <MorphingDialogContent
                        dismissOnClickOutside={false}
                        className="flex max-h-[calc(100dvh-2rem)] w-fit max-w-full flex-col overflow-hidden rounded-3xl bg-card px-6 py-4 text-card-foreground"
                    >
                        {children}
                    </MorphingDialogContent>
                </MorphingDialogContainer>
            </MorphingDialog>
            )}
        </div>
    );
}

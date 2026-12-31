import type { ChannelModelListing } from '@/api/share';

/**
 * 价格栏展示与计算标准为 6 位小数（见 lib/money.ts 的 formatPlainMoney），
 * 因此 0.000001 是既满足后端上架非零校验、又不会被四舍五入显示为 0、
 * 且在数字输入框内不触发科学计数法的最小正数单价。
 */
export const MIN_LISTING_PRICE = 0.000001;
export const MIN_LISTING_PRICE_TEXT = '0.000001';

/**
 * applyMinPriceToListings 将选中的模型批量设为最小正数单价（0.000001）。
 * - 文本模型：写入 input / output / cache_read / cache_write 四项。
 * - 生图模型：写入 media_supply.per_image。
 * - 生视频模型：写入 media_supply.per_video 与 per_second。
 * 未选中的行保持原引用不变。
 */
export function applyMinPriceToListings(
    rows: ChannelModelListing[],
    selectedNames: ReadonlySet<string>,
): { next: ChannelModelListing[]; count: number } {
    let count = 0;
    const next = rows.map((row) => {
        if (!selectedNames.has(row.name)) return row;
        count += 1;
        if (row.kind === 'image') {
            return {
                ...row,
                media_supply: {
                    ...row.media_supply,
                    per_image: MIN_LISTING_PRICE,
                },
            };
        }
        if (row.kind === 'video') {
            return {
                ...row,
                media_supply: {
                    ...row.media_supply,
                    per_video: MIN_LISTING_PRICE,
                    per_second: MIN_LISTING_PRICE,
                },
            };
        }
        return {
            ...row,
            supply_price: {
                input: MIN_LISTING_PRICE,
                output: MIN_LISTING_PRICE,
                cache_read: MIN_LISTING_PRICE,
                cache_write: MIN_LISTING_PRICE,
            },
        };
    });
    return { next, count };
}

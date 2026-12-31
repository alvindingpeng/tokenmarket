import { describe, expect, it } from 'vitest';
import type { ChannelModelListing } from '@/api/share';
import { formatPlainMoney } from '@/lib/money';
import { applyMinPriceToListings, MIN_LISTING_PRICE, MIN_LISTING_PRICE_TEXT } from './minPrice';

function listing(overrides: Partial<ChannelModelListing> & { name: string }): ChannelModelListing {
    return {
        listed: false,
        supply_price: { input: 0, output: 0, cache_read: 0, cache_write: 0 },
        ...overrides,
    };
}

describe('minimum listing price batch fill', () => {
    it('matches the 6-decimal pricing standard without scientific notation or rounding to zero', () => {
        expect(MIN_LISTING_PRICE).toBe(0.000001);
        expect(formatPlainMoney(MIN_LISTING_PRICE)).toBe(MIN_LISTING_PRICE_TEXT);
        expect(String(MIN_LISTING_PRICE)).toBe(MIN_LISTING_PRICE_TEXT);
    });

    it('fills text, image, and video models independently while keeping unselected rows untouched', () => {
        const untouched = listing({ name: 'keep-me', supply_price: { input: 5, output: 15, cache_read: 0.5, cache_write: 6 } });
        const rows: ChannelModelListing[] = [
            listing({ name: 'sub-text' }),
            listing({ name: 'free-image', kind: 'image', media_supply: {} }),
            listing({ name: 'free-video', kind: 'video', media_supply: {} }),
            untouched,
        ];
        const { next, count } = applyMinPriceToListings(rows, new Set(['sub-text', 'free-image', 'free-video']));

        expect(count).toBe(3);
        expect(next[0].supply_price).toEqual({
            input: MIN_LISTING_PRICE,
            output: MIN_LISTING_PRICE,
            cache_read: MIN_LISTING_PRICE,
            cache_write: MIN_LISTING_PRICE,
        });
        expect(next[1].media_supply?.per_image).toBe(MIN_LISTING_PRICE);
        expect(next[2].media_supply?.per_video).toBe(MIN_LISTING_PRICE);
        expect(next[2].media_supply?.per_second).toBe(MIN_LISTING_PRICE);
        expect(next[3]).toBe(untouched);
    });
});

import { describe, expect, it } from 'vitest';
import {
    formatGroupIDCsv,
    matchesChannelGroupFilter,
    parseGroupIDCsv,
    toggleGroupID,
} from './groupFilter';
import { ruleIsEmpty, type ModelAutoAddRule } from '@/api/model-rule';

describe('channel group filter helpers', () => {
    it('parses and formats positive integer CSVs sorted and deduplicated', () => {
        expect(parseGroupIDCsv('')).toEqual([]);
        expect(parseGroupIDCsv(' 3, 1, 2, 1, 0, -5, abc ')).toEqual([1, 2, 3]);
        expect(formatGroupIDCsv([4, 2, 2, 0, -1, 1])).toBe('1,2,4');
    });

    it('toggles group IDs in sorted order', () => {
        expect(toggleGroupID([1, 3], 2)).toEqual([1, 2, 3]);
        expect(toggleGroupID([1, 2, 3], 2)).toEqual([1, 3]);
    });

    it('matches channel group filters for all, ungrouped, and specific group ID', () => {
        expect(matchesChannelGroupFilter([], 'all')).toBe(true);
        expect(matchesChannelGroupFilter([1, 2], 'all')).toBe(true);
        expect(matchesChannelGroupFilter([], 'ungrouped')).toBe(true);
        expect(matchesChannelGroupFilter(undefined, 'ungrouped')).toBe(true);
        expect(matchesChannelGroupFilter([1], 'ungrouped')).toBe(false);
        expect(matchesChannelGroupFilter([1, 2], 2)).toBe(true);
        expect(matchesChannelGroupFilter([1, 2], 3)).toBe(false);
    });

    it('treats model auto-add rules with channel groups or min fill price as non-empty', () => {
        const base: ModelAutoAddRule = {
            mode: '',
            price_min: '',
            price_max: '',
            markup_min: '',
            markup_max: '',
            exclude: '',
            include: '',
            fill_price: '',
            channel_group_ids: '',
            exclude_channel_group_ids: '',
        };
        expect(ruleIsEmpty(base)).toBe(true);
        expect(ruleIsEmpty({ ...base, fill_price: 'min' })).toBe(false);
        expect(ruleIsEmpty({ ...base, channel_group_ids: '1,2' })).toBe(false);
        expect(ruleIsEmpty({ ...base, exclude_channel_group_ids: '3' })).toBe(false);
    });
});

export const CHANNEL_GROUP_COLOR_PRESETS = [
    '#3b82f6',
    '#10b981',
    '#f59e0b',
    '#ef4444',
    '#8b5cf6',
    '#ec4899',
    '#06b6d4',
    '#64748b',
] as const;

/** Parses a comma-separated positive integer ID string into a sorted unique number array. */
export function parseGroupIDCsv(raw: string | undefined): number[] {
    if (!raw || !raw.trim()) return [];
    const seen = new Set<number>();
    for (const part of raw.split(',')) {
        const n = Number.parseInt(part.trim(), 10);
        if (Number.isFinite(n) && n > 0) seen.add(n);
    }
    return Array.from(seen).sort((a, b) => a - b);
}

/** Formats a list of numeric group IDs into a sorted deduplicated CSV string. */
export function formatGroupIDCsv(ids: number[]): string {
    const unique = Array.from(new Set(ids.filter((n) => Number.isFinite(n) && n > 0))).sort((a, b) => a - b);
    return unique.join(',');
}

/** Toggles presence of an ID inside a sorted numeric array. */
export function toggleGroupID(ids: number[], target: number): number[] {
    if (ids.includes(target)) {
        return ids.filter((id) => id !== target);
    }
    return [...ids, target].sort((a, b) => a - b);
}

export type ChannelGroupFilterValue = 'all' | 'ungrouped' | number;

/** Matches a channel's group IDs against the active filter chip ('all', 'ungrouped', or a specific group ID). */
export function matchesChannelGroupFilter(
    channelGroupIDs: number[] | undefined,
    filter: ChannelGroupFilterValue
): boolean {
    if (filter === 'all') return true;
    const ids = channelGroupIDs ?? [];
    if (filter === 'ungrouped') return ids.length === 0;
    return ids.includes(filter);
}

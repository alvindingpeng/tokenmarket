import { useQuery } from '@tanstack/react-query';

export interface LeaderboardProvider {
    channel_code: string;
    provider: string;
    input_price: number;
    output_price: number;
    price_currency: string;
    latency_ms: number;
    uptime_7d: number;
    samples: number;
    available: boolean;
    metrics_source: string;
}

export interface LeaderboardModel {
    name: string;
    brand: string;
    kind: string;
    min_input_price: number;
    min_output_price: number;
    price_currency: string;
    avg_latency_ms: number;
    uptime_7d: number;
    requests_7d: number;
    provider_count: number;
    available: boolean;
    metrics_source: string;
    providers: LeaderboardProvider[];
}

export interface LeaderboardResponse {
    models: LeaderboardModel[];
    updated_at: string;
}

export type LeaderboardSort = 'requests' | 'price' | 'latency' | 'uptime';

export function useLeaderboard(q = '', sort: LeaderboardSort = 'requests') {
    const params = new URLSearchParams();
    if (q.trim()) params.set('q', q.trim());
    if (sort) params.set('sort', sort);
    const qs = params.toString();
    return useQuery({
        queryKey: ['public', 'leaderboard', q.trim(), sort],
        queryFn: async () => {
            const res = await fetch(`./api/v1/public/leaderboard${qs ? `?${qs}` : ''}`, { method: 'GET' });
            if (!res.ok) throw new Error(`HTTP ${res.status}`);
            const json = (await res.json()) as { data?: LeaderboardResponse };
            return json.data ?? { models: [], updated_at: '' };
        },
        staleTime: 30_000,
    });
}

import { useQuery } from '@tanstack/react-query';

export interface PublicMarketModel {
    name: string;
    brand: string;
    kind: string;
    available: boolean;
    channel_count: number;
    available_count: number;
    unpriced: boolean;
    min_input_price?: number;
    min_output_price?: number;
    min_per_call_price?: number;
    price_currency?: string;
    price_unit?: 'tokens' | 'image' | 'second' | 'video' | string;
    wait_ms?: number;
    success?: number;
    samples: number;
    metrics_source: string;
    quality_band?: {
        success?: string;
        latency?: string;
        availability?: string;
    };
}

export interface PublicMarketCatalogResponse {
    models: PublicMarketModel[];
    brands: string[];
    updated_at: string;
}

export function usePublicMarketModels() {
    return useQuery({
        queryKey: ['public', 'market', 'models'],
        queryFn: async () => {
            const res = await fetch('./api/v1/public/market/models', { method: 'GET' });
            if (!res.ok) throw new Error(`HTTP ${res.status}`);
            const json = (await res.json()) as { data?: PublicMarketCatalogResponse };
            return json.data ?? { models: [], brands: [], updated_at: '' };
        },
        staleTime: 60_000,
        retry: 1,
    });
}

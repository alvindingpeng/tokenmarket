import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';

export type PluginCloudSupport = 'native' | 'paste_callback' | 'desktop_only';

export type PluginRuntimeStatus = {
    available: boolean;
    runtime: 'bun' | 'node' | '';
    version?: string;
    path?: string;
    running: boolean;
};

export type PluginAuthPrompt = {
    type: string;
    key: string;
    message: string;
    messages?: Record<string, string>;
    placeholder?: string;
};

export type PluginAuthMethod = {
    index: number;
    type: 'oauth' | 'api' | string;
    label: string;
    labels?: Record<string, string>;
    placeholder?: string;
    keyless?: boolean;
    key_asked?: boolean;
    prompts?: PluginAuthPrompt[];
};

export type PluginOptionDesc = {
    key: string;
    label: string;
    labels?: Record<string, string>;
    description?: string;
    descriptions?: Record<string, string>;
    default?: boolean;
};

export type PluginProviderDesc = {
    id: string;
    package: string;
    name: string;
    icon?: string;
    base_url?: string;
    methods: PluginAuthMethod[];
    options?: PluginOptionDesc[];
    has_usage: boolean;
    has_checkin: boolean;
    static_models?: { id: string; name: string; protocols: number; context_length?: number }[];
};

export type PluginMarketItem = {
    package: string;
    name: string;
    icon?: string;
    providers?: string[];
    community?: boolean;
    kind?: string;
    summary?: Record<string, string>;
    cloud_support: PluginCloudSupport;
    repo?: string;
    url?: string;
    stars?: number;
    catalog_tier?: 'official' | 'discover' | string;
    installed: boolean;
    installed_id?: number;
    enabled: boolean;
    loaded_version?: string;
    load_error?: string;
};

export type InstalledPluginItem = {
    id: number;
    package: string;
    name: string;
    version: string;
    icon?: string;
    source: string;
    enabled: boolean;
    load_error?: string;
    providers: string[];
    options: Record<string, boolean | unknown>;
    provider_details?: PluginProviderDesc[];
    installed_at: string;
    updated_at: string;
};

export type PluginMarketResponse = {
    runtime: PluginRuntimeStatus;
    source: string;
    items: PluginMarketItem[];
    total?: number;
    catalog_total?: number;
    installed_count?: number;
    page?: number;
    page_size?: number;
    total_pages?: number;
};

export type PluginMarketQuery = {
    page?: number;
    pageSize?: number;
    tab?: string;
    q?: string;
    sort?: 'default' | 'stars' | 'name';
};

export type InstalledPluginsResponse = {
    runtime: PluginRuntimeStatus;
    items: InstalledPluginItem[];
};

export type PluginSignInBeginResponse = {
    done: boolean;
    session?: string;
    url?: string;
    instructions?: string;
    wait_mode?: 'auto' | 'code' | string;
    error?: string;
    saved?: { channel_key_id: number; name: string; provider: string };
};

export type PluginCheckinResult = {
    ok: boolean;
    message?: string;
};

export type PluginChannelBrief = {
    id: number;
    name: string;
    enabled: boolean;
    key_count: number;
};

export type PluginEnsureChannelResponse = {
    provider_id: string;
    channel_id: number;
    channel_name: string;
    created: boolean;
    channels: PluginChannelBrief[];
};

export function usePluginMarket(params: PluginMarketQuery = {}, enabled = true) {
    const page = params.page ?? 1;
    const pageSize = params.pageSize ?? 24;
    const tab = params.tab ?? 'all';
    const q = (params.q ?? '').trim();
    const sort = params.sort ?? 'default';
    return useQuery({
        queryKey: ['plugins', 'market', page, pageSize, tab, q, sort],
        queryFn: ({ signal }) => {
            const qs = new URLSearchParams();
            qs.set('page', String(page));
            qs.set('page_size', String(pageSize));
            if (tab && tab !== 'all') qs.set('tab', tab);
            if (q) qs.set('q', q);
            if (sort && sort !== 'default') qs.set('sort', sort);
            return apiRequest<PluginMarketResponse>(`/api/v1/plugins/market?${qs.toString()}`, { signal });
        },
        placeholderData: keepPreviousData,
        enabled,
        staleTime: 60_000,
    });
}

export function useInstalledPlugins(enabled = true) {
    return useQuery({
        queryKey: ['plugins', 'installed'],
        queryFn: ({ signal }) => apiRequest<InstalledPluginsResponse>('/api/v1/plugins/installed', { signal }),
        enabled,
    });
}

export function usePluginProviders(enabled = true) {
    return useQuery({
        queryKey: ['plugins', 'providers'],
        queryFn: ({ signal }) => apiRequest<PluginProviderDesc[]>('/api/v1/plugins/providers', { signal }),
        enabled,
    });
}

export function useInstallPlugin() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (pkg: string) =>
            apiRequest<InstalledPluginItem>('/api/v1/plugins/install', {
                method: 'POST',
                body: { package: pkg },
                timeoutMs: 120_000,
            }),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['plugins'] });
        },
    });
}

export function useTogglePlugin() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: ({ id, enabled }: { id: number; enabled: boolean }) =>
            apiRequest<void>(`/api/v1/plugins/${id}/toggle`, {
                method: 'POST',
                body: { enabled },
            }),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['plugins'] });
        },
    });
}

export function useUpdatePluginOptions() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: ({ id, options }: { id: number; options: Record<string, unknown> }) =>
            apiRequest<void>(`/api/v1/plugins/${id}/options`, {
                method: 'POST',
                body: { options },
            }),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['plugins'] });
        },
    });
}

export function useUninstallPlugin() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (id: number) =>
            apiRequest<void>(`/api/v1/plugins/${id}`, {
                method: 'DELETE',
            }),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['plugins'] });
        },
    });
}

export function useRefreshPluginMarket() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: () =>
            apiRequest<PluginMarketResponse>('/api/v1/plugins/market?refresh=1&page=1&page_size=1', {
                timeoutMs: 60_000,
            }),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['plugins', 'market'] });
        },
    });
}

export function useBeginPluginSignIn() {
    return useMutation({
        mutationFn: (payload: {
            channel_id: number;
            name: string;
            method_index: number;
            inputs?: Record<string, unknown>;
            enabled?: boolean;
            priority?: number;
        }) =>
            apiRequest<PluginSignInBeginResponse>('/api/v1/plugins/signin/begin', {
                method: 'POST',
                body: payload,
                timeoutMs: 60_000,
            }),
    });
}

export function useCompletePluginSignIn() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: {
            channel_id: number;
            name: string;
            session: string;
            code?: string;
            enabled?: boolean;
            priority?: number;
        }) =>
            apiRequest<{ channel_key_id: number; name: string; provider: string }>('/api/v1/plugins/signin/complete', {
                method: 'POST',
                body: payload,
                timeoutMs: 60_000,
            }),
        onSuccess: (_, vars) => {
            void qc.invalidateQueries({ queryKey: ['channel', vars.channel_id] });
            void qc.invalidateQueries({ queryKey: ['channelQuotaStatus', vars.channel_id] });
        },
    });
}

export function usePluginCheckin() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: { channel_id: number; key_name?: string }) =>
            apiRequest<PluginCheckinResult[]>('/api/v1/plugins/checkin', {
                method: 'POST',
                body: payload,
                timeoutMs: 60_000,
            }),
        onSuccess: (_, vars) => {
            void qc.invalidateQueries({ queryKey: ['channelQuotaStatus', vars.channel_id] });
        },
    });
}

export function useEnsurePluginChannel() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (provider_id: string) =>
            apiRequest<PluginEnsureChannelResponse>('/api/v1/plugins/ensure-channel', {
                method: 'POST',
                body: { provider_id },
            }),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['channels'] });
        },
    });
}

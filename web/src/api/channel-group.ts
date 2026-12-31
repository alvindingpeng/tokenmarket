import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';
import { POLL_SLOW } from '@/lib/polling';

export interface ChannelGroupPolicy {
    default_max_concurrency?: number;
    default_fill_price?: '' | 'on' | 'min' | 'off';
    default_model_auto_add?: boolean;
}

export interface ChannelGroup {
    id: number;
    user_id: number;
    name: string;
    color: string;
    description: string;
    sort_order: number;
    policy: ChannelGroupPolicy;
    created_at: string;
    updated_at: string;
    channel_ids: number[];
    channel_count: number;
}

export interface ChannelGroupAnalyticsItem {
    group_id: number;
    group_name: string;
    color: string;
    channel_count: number;
    request_count: number;
    request_success: number;
    request_failed: number;
    success_rate: number;
    input_tokens: number;
    output_tokens: number;
    user_cost: number;
    supply_cost: number;
    profit: number;
}

export const channelGroupQueryKey = ['channel-groups'] as const;

export function useChannelGroups(enabled = true) {
    return useQuery({
        queryKey: channelGroupQueryKey,
        queryFn: () => apiRequest<ChannelGroup[]>('/api/v1/channel-group/list'),
        enabled,
        staleTime: 30_000,
    });
}

function invalidateGroupDeps(qc: ReturnType<typeof useQueryClient>) {
    void qc.invalidateQueries({ queryKey: channelGroupQueryKey });
    void qc.invalidateQueries({ queryKey: ['channels'] });
    void qc.invalidateQueries({ queryKey: ['groups'] });
}

export function useCreateChannelGroup() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: {
            name: string;
            color: string;
            description: string;
            sort_order?: number;
            policy?: ChannelGroupPolicy;
            channel_ids?: number[];
        }) => apiRequest<ChannelGroup>('/api/v1/channel-group/create', { method: 'POST', body: payload }),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useUpdateChannelGroup() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: {
            id: number;
            name: string;
            color: string;
            description: string;
            sort_order?: number;
            policy?: ChannelGroupPolicy;
        }) => apiRequest<ChannelGroup>('/api/v1/channel-group/update', { method: 'POST', body: payload }),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useDeleteChannelGroup() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (id: number) => apiRequest<null>(`/api/v1/channel-group/delete/${id}`, { method: 'DELETE' }),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useSetChannelGroupMembers() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: { id: number; channel_ids: number[] }) =>
            apiRequest<ChannelGroup>('/api/v1/channel-group/members', { method: 'POST', body: payload }),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useBatchChannelGroupEnable() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: { id: number; enabled: boolean }) =>
            apiRequest<{ count: number }>('/api/v1/channel-group/batch/enable', { method: 'POST', body: payload }),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useBatchChannelGroupConcurrency() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: { id: number; max_concurrency: number }) =>
            apiRequest<{ count: number }>('/api/v1/channel-group/batch/concurrency', { method: 'POST', body: payload }),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useBatchChannelGroupBreakerReset() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: { id: number }) =>
            apiRequest<{ count: number }>('/api/v1/channel-group/batch/breaker-reset', { method: 'POST', body: payload }),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useBatchChannelGroupAutoAdd() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: { id: number }) =>
            apiRequest<{ channels: number; added: number; failed: number }>(
                '/api/v1/channel-group/batch/auto-add',
                { method: 'POST', body: payload }
            ),
        onSuccess: () => invalidateGroupDeps(qc),
    });
}

export function useChannelGroupAnalytics(range: { start_date?: string; end_date?: string }, enabled = true) {
    const params = new URLSearchParams();
    if (range.start_date) params.set('start_date', range.start_date);
    if (range.end_date) params.set('end_date', range.end_date);
    const qs = params.toString();
    return useQuery({
        queryKey: ['channel-groups', 'analytics', range.start_date ?? '', range.end_date ?? ''],
        queryFn: () =>
            apiRequest<{ items: ChannelGroupAnalyticsItem[] }>(
                `/api/v1/channel-group/analytics${qs ? `?${qs}` : ''}`
            ),
        enabled,
        refetchInterval: POLL_SLOW,
    });
}

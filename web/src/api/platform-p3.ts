import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';
import { POLL_SLOW } from '@/lib/polling';

export interface ClusterStatus {
    instance_id: string;
    ha_enabled: boolean;
    redis_enabled: boolean;
    redis_connected: boolean;
    is_leader: boolean;
    leader_owner: string;
    lease_name: string;
    lease_seconds: number;
    db_dialect: string;
}

export interface CacheStats {
    enabled: boolean;
    semantic_enabled: boolean;
    ttl_seconds: number;
    max_entries: number;
    price_ratio: number;
    entries: number;
    hits: number;
    misses: number;
    saved_upstream_cost: number;
    billed_cache_cost: number;
}

export interface ObservabilityStats {
    otel_enabled: boolean;
    otel_sent: number;
    otel_errors: number;
    langfuse_enabled: boolean;
    langfuse_sent: number;
    langfuse_errors: number;
    sink_enabled: boolean;
    sink_sent: number;
    sink_errors: number;
    dropped: number;
    queue_depth: number;
}

export interface MCPToolSpec {
    name: string;
    description?: string;
}

export interface MCPServer {
    id: number;
    name: string;
    slug: string;
    description: string;
    endpoint_url: string;
    auth_type: 'none' | 'bearer' | 'header';
    auth_header?: string;
    auth_configured: boolean;
    price_per_call: number;
    timeout_seconds: number;
    enabled: boolean;
    public: boolean;
    tools: MCPToolSpec[];
    total_calls: number;
    total_revenue: number;
}

export interface MCPServerInput {
    name: string;
    slug: string;
    description?: string;
    endpoint_url: string;
    auth_type: 'none' | 'bearer' | 'header';
    auth_header?: string;
    auth_secret?: string;
    price_per_call: number;
    timeout_seconds?: number;
    enabled: boolean;
    public: boolean;
}

export interface MCPCallLog {
    id: number;
    server_slug: string;
    method: string;
    tool_name: string;
    status_code: number;
    duration_ms: number;
    cost: number;
    error_msg?: string;
    created_at: string;
}

export function useClusterStatus() {
    return useQuery({
        queryKey: ['platform', 'cluster'],
        queryFn: () => apiRequest<ClusterStatus>('/api/v1/cluster/status'),
        refetchInterval: POLL_SLOW,
    });
}

export function useCacheStats() {
    return useQuery({
        queryKey: ['platform', 'cache'],
        queryFn: () => apiRequest<CacheStats>('/api/v1/cache/stats'),
        refetchInterval: POLL_SLOW,
    });
}

export function useClearCache() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: () => apiRequest<{ cleared: boolean }>('/api/v1/cache/clear', { method: 'POST' }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['platform', 'cache'] }),
    });
}

export function useObservabilityStats() {
    return useQuery({
        queryKey: ['platform', 'observability'],
        queryFn: () => apiRequest<ObservabilityStats>('/api/v1/observability/stats'),
        refetchInterval: POLL_SLOW,
    });
}

export function useTestObservability() {
    return useMutation({
        mutationFn: (target: 'otel' | 'langfuse' | 'sink') =>
            apiRequest<{ ok: boolean }>('/api/v1/observability/test', {
                method: 'POST',
                body: { target },
            }),
    });
}

export function useAdminMCPServers() {
    return useQuery({
        queryKey: ['mcp', 'admin', 'servers'],
        queryFn: () => apiRequest<MCPServer[]>('/api/v1/admin/mcp/servers'),
    });
}

export function usePublicMCPServers() {
    return useQuery({
        queryKey: ['mcp', 'public', 'servers'],
        queryFn: () => apiRequest<MCPServer[]>('/api/v1/mcp/servers'),
    });
}

export function useCreateMCPServer() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (input: MCPServerInput) =>
            apiRequest<MCPServer>('/api/v1/admin/mcp/servers', { method: 'POST', body: input }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['mcp'] }),
    });
}

export function useDeleteMCPServer() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (id: number) =>
            apiRequest<{ deleted: boolean }>(`/api/v1/admin/mcp/servers/${id}`, { method: 'DELETE' }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['mcp'] }),
    });
}

export function useSyncMCPTools() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (id: number) =>
            apiRequest<MCPServer>(`/api/v1/admin/mcp/servers/${id}/sync`, { method: 'POST' }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['mcp'] }),
    });
}

export function useMCPCallLogs() {
    return useQuery({
        queryKey: ['mcp', 'logs'],
        queryFn: () => apiRequest<MCPCallLog[]>('/api/v1/mcp/logs?limit=20'),
    });
}

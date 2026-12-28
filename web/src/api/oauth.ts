import { queryOptions, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';

export interface OAuthPublicProvider {
    id: string;
    name: string;
    enabled: boolean;
}

export interface UserOAuthBinding {
    id: number;
    user_id: number;
    provider: string;
    provider_uid: string;
    email: string;
    display_name: string;
    avatar_url: string;
    created_at: string;
}

export const oauthProvidersQueryOptions = queryOptions({
    queryKey: ['oauth', 'providers'],
    queryFn: async () => {
        const res = await fetch('./api/v1/oauth/providers', { method: 'GET' });
        if (!res.ok) return [] as OAuthPublicProvider[];
        const json = (await res.json()) as { data?: OAuthPublicProvider[] };
        return json.data ?? [];
    },
    staleTime: 60_000,
});

export function useOAuthBindings() {
    return useQuery({
        queryKey: ['oauth', 'bindings'],
        queryFn: () => apiRequest<UserOAuthBinding[]>('/api/v1/oauth/bindings'),
    });
}

export function useUnbindOAuth() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (provider: string) =>
            apiRequest<{ unbound: boolean }>(`/api/v1/oauth/bindings/${encodeURIComponent(provider)}`, {
                method: 'DELETE',
            }),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['oauth', 'bindings'] }),
    });
}

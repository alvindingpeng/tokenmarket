import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';
import { POLL_SLOW } from '@/lib/polling';

export interface QuotaPackPlan {
    id: number;
    name: string;
    description: string;
    price: number;
    quota_amount: number;
    duration_days: number;
    daily_limit: number;
    allowed_models: string[];
    discount_ratio?: number;
    grant_tier?: string;
    auto_renew?: boolean;
    enabled: boolean;
    sort_order: number;
    created_at: string;
    updated_at: string;
}

export interface UserQuotaPack {
    id: number;
    user_id: number;
    plan_id: number;
    plan_name: string;
    total_quota: number;
    used_quota: number;
    daily_limit: number;
    daily_used: number;
    daily_reset_day: string;
    allowed_models: string[];
    starts_at: string;
    expires_at: string;
    status: 'active' | 'exhausted' | 'expired' | string;
    created_at: string;
}

export interface QuotaPackPlanInput {
    name: string;
    description: string;
    price: number;
    quota_amount: number;
    duration_days: number;
    daily_limit: number;
    allowed_models: string[];
    discount_ratio?: number;
    grant_tier?: string;
    auto_renew?: boolean;
    enabled: boolean;
    sort_order: number;
}

export function useQuotaPackPlans() {
    return useQuery({
        queryKey: ['quota-packs', 'plans'],
        queryFn: () => apiRequest<{ items: QuotaPackPlan[] }>('/api/v1/quota-packs/plans'),
        refetchInterval: POLL_SLOW,
    });
}

export function useMyQuotaPacks() {
    return useQuery({
        queryKey: ['quota-packs', 'my'],
        queryFn: () => apiRequest<{ items: UserQuotaPack[] }>('/api/v1/quota-packs/my'),
        refetchInterval: POLL_SLOW,
    });
}

export function usePurchaseQuotaPack() {
    const queryClient = useQueryClient();
    return useMutation({
        mutationFn: (planId: number) =>
            apiRequest<UserQuotaPack>('/api/v1/quota-packs/purchase', {
                method: 'POST',
                body: { plan_id: planId },
            }),
        onSuccess: () => {
            void queryClient.invalidateQueries({ queryKey: ['quota-packs'] });
            void queryClient.invalidateQueries({ queryKey: ['wallet'] });
        },
    });
}

export function useAdminQuotaPackPlans() {
    return useQuery({
        queryKey: ['admin', 'quota-packs', 'plans'],
        queryFn: () => apiRequest<{ items: QuotaPackPlan[] }>('/api/v1/admin/quota-packs/plans'),
    });
}

export function useCreateQuotaPackPlan() {
    const queryClient = useQueryClient();
    return useMutation({
        mutationFn: (input: QuotaPackPlanInput) =>
            apiRequest<QuotaPackPlan>('/api/v1/admin/quota-packs/plans', {
                method: 'POST',
                body: input,
            }),
        onSuccess: () => {
            void queryClient.invalidateQueries({ queryKey: ['admin', 'quota-packs'] });
            void queryClient.invalidateQueries({ queryKey: ['quota-packs'] });
        },
    });
}

export function useUpdateQuotaPackPlan() {
    const queryClient = useQueryClient();
    return useMutation({
        mutationFn: ({ id, input }: { id: number; input: QuotaPackPlanInput }) =>
            apiRequest<QuotaPackPlan>(`/api/v1/admin/quota-packs/plans/${id}`, {
                method: 'PUT',
                body: input,
            }),
        onSuccess: () => {
            void queryClient.invalidateQueries({ queryKey: ['admin', 'quota-packs'] });
            void queryClient.invalidateQueries({ queryKey: ['quota-packs'] });
        },
    });
}

export function useDeleteQuotaPackPlan() {
    const queryClient = useQueryClient();
    return useMutation({
        mutationFn: (id: number) =>
            apiRequest<string>(`/api/v1/admin/quota-packs/plans/${id}`, {
                method: 'DELETE',
            }),
        onSuccess: () => {
            void queryClient.invalidateQueries({ queryKey: ['admin', 'quota-packs'] });
            void queryClient.invalidateQueries({ queryKey: ['quota-packs'] });
        },
    });
}

export function useAdminGrantQuotaPack() {
    const queryClient = useQueryClient();
    return useMutation({
        mutationFn: ({ userId, planId }: { userId: number; planId: number }) =>
            apiRequest<UserQuotaPack>('/api/v1/admin/quota-packs/grant', {
                method: 'POST',
                body: { user_id: userId, plan_id: planId },
            }),
        onSuccess: () => {
            void queryClient.invalidateQueries({ queryKey: ['quota-packs'] });
        },
    });
}

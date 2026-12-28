import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';

export type GuardAction = 'block' | 'redact' | 'audit';

export interface GuardRule {
    id: number;
    word: string;
    category: string;
    action: GuardAction;
    enabled: boolean;
    created_at: string;
    updated_at: string;
}

export interface GuardTestResult {
    local: {
        blocked: boolean;
        action: string;
        matches?: { word: string; category: string; action: string }[];
        categories?: Record<string, boolean>;
        redacted?: string;
    };
    external?: {
        results: { flagged: boolean; categories: Record<string, boolean>; category_scores: Record<string, number> }[];
    };
    flagged: boolean;
}

const GUARD_RULES_KEY = ['guard', 'rules'] as const;

export function useGuardRules() {
    return useQuery({
        queryKey: GUARD_RULES_KEY,
        queryFn: () => apiRequest<{ items: GuardRule[] }>('/api/v1/guard/rules'),
    });
}

export function useCreateGuardRule() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (body: { word: string; category: string; action: GuardAction; enabled?: boolean }) =>
            apiRequest<GuardRule>('/api/v1/guard/rules', { method: 'POST', body }),
        onSuccess: () => qc.invalidateQueries({ queryKey: GUARD_RULES_KEY }),
    });
}

export function useImportGuardRules() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (body: { words: string; category: string; action: GuardAction }) =>
            apiRequest<{ created: number; skipped: number }>('/api/v1/guard/rules/import', { method: 'POST', body }),
        onSuccess: () => qc.invalidateQueries({ queryKey: GUARD_RULES_KEY }),
    });
}

export function useUpdateGuardRule() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (body: { id: number; word: string; category: string; action: GuardAction; enabled: boolean }) =>
            apiRequest<GuardRule>(`/api/v1/guard/rules/${body.id}`, { method: 'PUT', body }),
        onSuccess: () => qc.invalidateQueries({ queryKey: GUARD_RULES_KEY }),
    });
}

export function useDeleteGuardRule() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (id: number) =>
            apiRequest<null>(`/api/v1/guard/rules/${id}`, { method: 'DELETE' }),
        onSuccess: () => qc.invalidateQueries({ queryKey: GUARD_RULES_KEY }),
    });
}

export function useTestGuardText() {
    return useMutation({
        mutationFn: (text: string) =>
            apiRequest<GuardTestResult>('/api/v1/guard/test', { method: 'POST', body: { text } }),
    });
}

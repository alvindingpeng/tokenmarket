import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';

export type CompactStrategy = 'prune' | 'summarize' | 'hybrid';

export interface ContextCompactRule {
    id: number;
    user_id: number;
    model_pattern: string;
    enabled: boolean;
    strategy: CompactStrategy;
    trigger_tokens: number;
    keep_recent_turns: number;
    max_tool_result_chars: number;
    summary_model: string;
    summary_max_tokens: number;
    summary_prompt: string;
    trigger_count: number;
    tokens_saved: number;
    last_triggered_at?: string;
    created_at: string;
    updated_at: string;
}

export interface ContextCompactRulesResponse {
    items: ContextCompactRule[];
    total_triggers: number;
    total_tokens_saved: number;
}

export interface ContextCompactRuleInput {
    model_pattern: string;
    enabled?: boolean;
    strategy: CompactStrategy;
    trigger_tokens: number;
    keep_recent_turns: number;
    max_tool_result_chars: number;
    summary_model?: string;
    summary_max_tokens?: number;
    summary_prompt?: string;
}

const QUERY_KEY = ['context-compact', 'rules'];

export function useContextCompactRules() {
    return useQuery({
        queryKey: QUERY_KEY,
        queryFn: () => apiRequest<ContextCompactRulesResponse>('/api/v1/context-compact/rules'),
    });
}

export function useCreateContextCompactRule() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (input: ContextCompactRuleInput) =>
            apiRequest<ContextCompactRule>('/api/v1/context-compact/rules', {
                method: 'POST',
                body: input,
            }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: QUERY_KEY }),
    });
}

export function useUpdateContextCompactRule() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: ({ id, input }: { id: number; input: ContextCompactRuleInput }) =>
            apiRequest<ContextCompactRule>(`/api/v1/context-compact/rules/${id}`, {
                method: 'PUT',
                body: input,
            }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: QUERY_KEY }),
    });
}

export function useDeleteContextCompactRule() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (id: number) =>
            apiRequest<{ deleted: number }>(`/api/v1/context-compact/rules/${id}`, {
                method: 'DELETE',
            }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: QUERY_KEY }),
    });
}

export type CompactPreviewProtocol = 'responses' | 'openai' | 'anthropic';

export interface ContextCompactPreviewRequest {
    rule_id?: number;
    rule?: ContextCompactRuleInput;
    protocol: CompactPreviewProtocol;
    sample_turns?: number;
    sample_tool_len?: number;
}

export interface ContextCompactPreviewResponse {
    protocol: CompactPreviewProtocol;
    model_pattern: string;
    trigger_tokens: number;
    keep_recent_turns: number;
    tokens_before: number;
    tokens_after: number;
    tokens_saved: number;
    saved_percent: number;
    compacted: boolean;
    strategy_used: string;
    would_summarize: boolean;
    reason: 'compacted' | 'below_trigger_threshold' | 'within_keep_recent_turns' | 'no_reducible_content' | 'invalid_body';
}

export function usePreviewContextCompact() {
    return useMutation({
        mutationFn: (input: ContextCompactPreviewRequest) =>
            apiRequest<ContextCompactPreviewResponse>('/api/v1/context-compact/preview', {
                method: 'POST',
                body: input,
            }),
    });
}

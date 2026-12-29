import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';

export interface PromptTemplate {
    id: number;
    user_id: number;
    org_id?: number;
    slug: string;
    name: string;
    description: string;
    version: number;
    system_prompt: string;
    user_template: string;
    default_model: string;
    temperature?: number;
    max_tokens?: number;
    variables: string[];
    enabled: boolean;
    created_at: string;
    updated_at: string;
}

export interface PromptTemplateInput {
    slug: string;
    name: string;
    description?: string;
    system_prompt: string;
    user_template?: string;
    default_model?: string;
    temperature?: number;
    max_tokens?: number;
    enabled?: boolean;
}

export function usePromptTemplates() {
    return useQuery({
        queryKey: ['prompts'],
        queryFn: async () => {
            const data = await apiRequest<{ items: PromptTemplate[] }>('/api/v1/prompts');
            return data.items ?? [];
        },
    });
}

export function useCreatePromptTemplate() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (input: PromptTemplateInput) =>
            apiRequest<PromptTemplate>('/api/v1/prompts', { method: 'POST', body: input }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['prompts'] }),
    });
}

export function useUpdatePromptTemplate() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: ({ id, input }: { id: number; input: PromptTemplateInput }) =>
            apiRequest<PromptTemplate>(`/api/v1/prompts/${id}`, { method: 'PUT', body: input }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['prompts'] }),
    });
}

export function useDeletePromptTemplate() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (id: number) =>
            apiRequest<{ deleted: number }>(`/api/v1/prompts/${id}`, { method: 'DELETE' }),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['prompts'] }),
    });
}

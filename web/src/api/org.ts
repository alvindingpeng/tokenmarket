import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiRequest } from './client';

export type OrgRole = 'owner' | 'admin' | 'developer' | 'billing' | 'viewer';

export interface Organization {
    id: number;
    name: string;
    slug: string;
    description: string;
    owner_user_id: number;
    balance: number;
    frozen: number;
    credit_limit: number;
    total_spent: number;
    monthly_budget: number;
    sso_email_domains?: string[];
    enabled: boolean;
    created_at: string;
    my_role?: OrgRole;
    member_count?: number;
    api_key_count?: number;
    month_spent?: number;
}

export interface OrgMember {
    id: number;
    org_id: number;
    user_id: number;
    username: string;
    email: string;
    role: OrgRole;
    created_at: string;
}

export function useOrgList() {
    return useQuery({
        queryKey: ['orgs'],
        queryFn: () => apiRequest<Organization[]>('/api/v1/orgs'),
    });
}

export function useOrgMembers(orgId: number | null) {
    return useQuery({
        queryKey: ['orgs', orgId, 'members'],
        queryFn: () => apiRequest<OrgMember[]>(`/api/v1/orgs/${orgId}/members`),
        enabled: Boolean(orgId),
    });
}

export function useCreateOrg() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: (payload: { name: string; description?: string; sso_email_domains?: string[] }) =>
            apiRequest<Organization>('/api/v1/orgs', {
                method: 'POST',
                body: payload,
            }),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['orgs'] }),
    });
}

export function useAddOrgMember() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: ({ orgId, identifier, role }: { orgId: number; identifier: string; role: OrgRole }) =>
            apiRequest<OrgMember>(`/api/v1/orgs/${orgId}/members`, {
                method: 'POST',
                body: { identifier, role },
            }),
        onSuccess: (_data, vars) => {
            void qc.invalidateQueries({ queryKey: ['orgs'] });
            void qc.invalidateQueries({ queryKey: ['orgs', vars.orgId, 'members'] });
        },
    });
}

export function useRemoveOrgMember() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: ({ orgId, userId }: { orgId: number; userId: number }) =>
            apiRequest<{ removed: boolean }>(`/api/v1/orgs/${orgId}/members/${userId}`, {
                method: 'DELETE',
            }),
        onSuccess: (_data, vars) => {
            void qc.invalidateQueries({ queryKey: ['orgs'] });
            void qc.invalidateQueries({ queryKey: ['orgs', vars.orgId, 'members'] });
        },
    });
}

export function useTransferToOrg() {
    const qc = useQueryClient();
    return useMutation({
        mutationFn: ({ orgId, amount }: { orgId: number; amount: number }) =>
            apiRequest<Organization>(`/api/v1/orgs/${orgId}/transfer`, {
                method: 'POST',
                body: { amount },
            }),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['orgs'] });
            void qc.invalidateQueries({ queryKey: ['wallet'] });
            void qc.invalidateQueries({ queryKey: ['user', 'status'] });
        },
    });
}

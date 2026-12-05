import { useQuery } from '@tanstack/react-query';
import { apiRequest } from './client';
import { POLL_SLOW } from '@/lib/polling';

export interface ReferralReward {
    id: number;
    inviter_id: number;
    invitee_id: number;
    trigger_kind: 'register' | 'recharge' | string;
    source_key: string;
    base_amount: number;
    rate: number;
    reward_amount: number;
    created_at: string;
}

export interface ReferralRewardAdminView extends ReferralReward {
    inviter_name: string;
    invitee_name: string;
}

export interface ReferralSummary {
    enabled: boolean;
    invite_code: string;
    invited_count: number;
    total_earned: number;
    register_bonus: number;
    commission_rate: number;
    commission_cap: number;
    recent_rewards: ReferralReward[];
}

export function useReferralSummary() {
    return useQuery({
        queryKey: ['referral', 'summary'],
        queryFn: () => apiRequest<ReferralSummary>('/api/v1/referral/summary'),
        refetchInterval: POLL_SLOW,
    });
}

export function useAdminReferralRewards(limit = 30, offset = 0) {
    return useQuery({
        queryKey: ['admin', 'referral', 'rewards', limit, offset],
        queryFn: () =>
            apiRequest<{ items: ReferralRewardAdminView[]; total: number }>(
                `/api/v1/admin/referral/rewards?limit=${limit}&offset=${offset}`,
            ),
    });
}

import { queryOptions, useQuery } from '@tanstack/react-query';
import { apiRequest } from './client';

// WalletSummary 钱包摘要: 余额口径(可用/冻结)与累计口径(消费/充值/收益)一次取回。
export type WalletSummary = {
    // 上面所有金额的币种(账面/收益池口径, 后端 model.LedgerCurrency, 恒 USD)。
    // **不要**用提现口径上的 currency 标这里的金额 —— 那是 rate 的目标币种(恒 CNY),
    // 拿它标金额会把美元数字读成人民币, 差约 7 倍。缺失时不标注, 既不猜 CNY 也不猜 USD。
    pool_currency?: string;
    balance: number;
    frozen: number;
    total_spent: number;
    total_revenue: number;
    total_recharged: number;
};

// LedgerKind 余额流水类型: 预扣/结算/释放/调账/充值/赠送/兑换。
export type LedgerKind = 'reserve' | 'settle' | 'release' | 'adjust' | 'topup' | 'bonus' | 'redemption';

// LedgerRow 余额流水行; amount 为可用余额净变动, frozen 为冻结额变动, cost 为本次实际费用。
// 钱包页与计费页读的是同一个后端端点, 这里只有这一份类型定义(此前 billing.ts 另有一份
// BalanceLedger, 还把 request_id 写成了 string, 与实际返回的数字不符)。
export type LedgerRow = {
    id: number;
    user_id: number;
    kind: LedgerKind | string;
    amount: number;
    frozen: number;
    cost: number;
    balance_after: number;
    request_id: number;
    model_name: string;
    actor_id: number;
    actor_name: string;
    note: string;
    created_at: string;
};

// LedgerQuery 余额流水查询参数; kind 为空取全部, userId 为 0 表示按当前身份(普通用户恒为自己)。
export type LedgerQuery = {
    kind?: string;
    limit?: number;
    offset?: number;
    userId?: number;
};

// balanceLedgerQueryOptions 余额流水的查询配置, 钱包页与计费页共用。
// 键统一挂在 ['wallet'] 下: 兑换/调账后失效 ['wallet'] 即可同时刷新摘要与流水。
export function balanceLedgerQueryOptions(query: LedgerQuery = {}) {
    const limit = query.limit ?? 20;
    const offset = query.offset ?? 0;
    const userId = query.userId ?? 0;
    const params = new URLSearchParams({ limit: String(limit), offset: String(offset) });
    if (query.kind) params.set('kind', query.kind);
    if (userId) params.set('user_id', String(userId));
    return queryOptions({
        queryKey: ['wallet', 'ledger', query.kind ?? '', limit, offset, userId],
        queryFn: () => apiRequest<{ items: LedgerRow[]; total: number }>('/api/v1/stats/balance/ledger?' + params.toString()),
        placeholderData: (previous) => previous,
    });
}

// useWalletSummary 钱包摘要; 兑换/调账后按 ['wallet'] 失效即可刷新。
export function useWalletSummary() {
    return useQuery({
        queryKey: ['wallet', 'summary'],
        queryFn: () => apiRequest<WalletSummary>('/api/v1/wallet/summary'),
    });
}

// useWalletLedger 钱包页流水: 一次取 50 条, kind 为空取全部。管理员看自己也要显式传 user_id。
export function useWalletLedger(kind: string, userId: number) {
    return useQuery(balanceLedgerQueryOptions({ kind, userId, limit: 50 }));
}

export interface AutoRechargeConfig {
    enabled: boolean;
    threshold: number;
    amount: number;
    credit_limit?: number;
    last_at?: number;
}

export function useAutoRecharge() {
    return useQuery({
        queryKey: ['billing', 'auto-recharge'],
        queryFn: () => apiRequest<AutoRechargeConfig>('/api/v1/billing/auto-recharge'),
    });
}

export function updateAutoRecharge(payload: { enabled: boolean; threshold: number; amount: number }) {
    return apiRequest<AutoRechargeConfig>('/api/v1/billing/auto-recharge', {
        method: 'PUT',
        body: payload,
    });
}

export function monthlyInvoiceUrl(month: string, format: 'html' | 'csv', orgId = 0) {
    const params = new URLSearchParams({ month, format });
    if (orgId > 0) params.set('org_id', String(orgId));
    return `./api/v1/billing/invoice?${params.toString()}`;
}

export interface BillingProfile {
    org_id: number;
    invoice_title: string;
    invoice_tax_id: string;
    invoice_address: string;
    billing_email: string;
}

export function useBillingProfile(orgId = 0) {
    return useQuery({
        queryKey: ['billing', 'profile', orgId],
        queryFn: () =>
            apiRequest<BillingProfile>(`/api/v1/billing/profile${orgId > 0 ? `?org_id=${orgId}` : ''}`),
    });
}

export function updateBillingProfile(payload: BillingProfile) {
    return apiRequest<BillingProfile>('/api/v1/billing/profile', {
        method: 'PUT',
        body: payload,
    });
}

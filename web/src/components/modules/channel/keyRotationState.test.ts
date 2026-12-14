import { describe, expect, it } from 'vitest';
import { emptyFormState, fromChannel, grantKey, inheritChannelGrantsForNewKey, toChannelConfig, toChannelDetail } from './state';
import type { ChannelDetail, KeyRotationStrategy } from '@/api/channel';

// 这一组守的是 key_rotation_strategy 在表单里的三个边界:
// 读回来是"实际生效的值", 新建时有个明确的默认值, 提交时恒带值。
//
// 为什么值得单测: 这一列在落库层是 NOT NULL DEFAULT 'roundrobin'。
// 若 fromChannel 在缺省时不给值, 表单里那一栏会是空的, 保存时按空串提交 ——
// 后端会把现有策略覆盖成空串, 下一轮 SelectChannelKey 落进 default 分支转圈,
// 症状是"改过策略的渠道自己变回轮询", 而且没有任何报错。

function baseChannel(overrides: Partial<ChannelDetail> = {}): ChannelDetail {
    return {
        id: 1, name: 'ch', dialect: 'generic', enabled: true,
        base_url: 'https://up.example.com',
        openai_chat_completion_path: '/v1/chat/completions',
        openai_response_path: '/v1/responses',
        anthropic_message_path: '/v1/messages',
        keys: [], egresses: [], models: [], grants: [], proxy: false,
        custom_header: [], param_override: '', channel_proxy: '', match_regex: '',
        model_auto_add: false,
        ...overrides,
    } as ChannelDetail;
}

describe('key_rotation_strategy 的表单状态', () => {
    it('读回时带出已有的策略', () => {
        const state = fromChannel(baseChannel({ key_rotation_strategy: 'failover' }));
        expect(state.key_rotation_strategy).toBe('failover');
    });

    // 历史渠道这一列可能缺省(读侧 DTO 是可选的): 与后端列默认值保持同一个值,
    // 这样界面上看到的就是"接下来会实际生效的那个", 不是空。
    it('缺省时回落到 roundrobin, 与后端列默认值一致', () => {
        expect(fromChannel(baseChannel()).key_rotation_strategy).toBe('roundrobin');
    });

    it('新建渠道默认 roundrobin', () => {
        expect(emptyFormState.key_rotation_strategy).toBe('roundrobin');
    });

    it('四种策略都能原样读回并提交（含按剩余订阅余量均衡 quota_balance）', () => {
        const strategies: KeyRotationStrategy[] = ['roundrobin', 'quota_balance', 'random', 'failover'];
        for (const strategy of strategies) {
            const state = fromChannel(baseChannel({ key_rotation_strategy: strategy }));
            expect(state.key_rotation_strategy).toBe(strategy);
            expect(toChannelConfig(state).key_rotation_strategy).toBe(strategy);
        }
    });

    it('单 Key 订阅额度护栏与上游余额主动探测配置往返无损', () => {
        const detail = baseChannel({
            key_rotation_strategy: 'quota_balance',
            balance_probe_preset: 'custom',
            balance_probe_url: 'https://api.example.com/quota',
            balance_probe_path: 'data.remaining',
            balance_probe_limit_path: 'data.limit',
            balance_probe_used_path: 'data.used',
            balance_probe_scale: 500000,
            balance_probe_interval_minutes: 15,
            keys: [
                {
                    name: 'key-1',
                    key: 'sk-1',
                    enabled: true,
                    priority: 2,
                    quota_unit: 'usd',
                    quota_window: '5h',
                    quota_limit: 20,
                    quota_guard_percent: 92,
                    quota_used_offset: 3.5,
                    quota_strict: true,
                    quota_secondary_window: '7d',
                    quota_secondary_limit: 80,
                    quota_secondary_used_offset: 12,
                },
            ],
        });
        const state = fromChannel(detail);
        expect(state.balance_probe_preset).toBe('custom');
        expect(state.balance_probe_interval_minutes).toBe(15);
        expect(state.keys[0].quota_limit).toBe(20);
        expect(state.keys[0].quota_secondary_window).toBe('7d');

        const submitted = toChannelDetail(state, 39);
        expect(submitted.key_rotation_strategy).toBe('quota_balance');
        expect(submitted.balance_probe_preset).toBe('custom');
        expect(submitted.balance_probe_url).toBe('https://api.example.com/quota');
        expect(submitted.balance_probe_scale).toBe(500000);
        expect(submitted.keys[0].quota_limit).toBe(20);
        expect(submitted.keys[0].quota_guard_percent).toBe(92);
        expect(submitted.keys[0].quota_used_offset).toBe(3.5);
        expect(submitted.keys[0].quota_strict).toBe(true);
        expect(submitted.keys[0].quota_secondary_window).toBe('7d');
        expect(submitted.keys[0].quota_secondary_limit).toBe(80);
    });

    // 必须恒带值: 缺省提交会被后端当作空串, 把现有策略冲掉。
    it('提交时恒带值, 不会因为表单未设置而变空', () => {
        expect(toChannelConfig(emptyFormState).key_rotation_strategy).toBe('roundrobin');
        expect(toChannelDetail(emptyFormState, 0).key_rotation_strategy).toBe('roundrobin');
    });

    it('创建与更新提交的是同一份值(create 用 id=0, update 用已有 id)', () => {
        const state = { ...emptyFormState, key_rotation_strategy: 'random' as KeyRotationStrategy };
        expect(toChannelDetail(state, 0).key_rotation_strategy).toBe('random');
        expect(toChannelDetail(state, 7).key_rotation_strategy).toBe('random');
    });

    it('历史 grant_pool_roundrobin 归一为 roundrobin', () => {
        const state = fromChannel(baseChannel({ key_rotation_strategy: 'grant_pool_roundrobin' }));
        expect(state.key_rotation_strategy).toBe('roundrobin');
        expect(toChannelConfig(state).key_rotation_strategy).toBe('roundrobin');
    });

    it('新增 Key 自动继承渠道已有模型授权（按协议位并集）', () => {
        const existing = new Map<string, number>([
            [grantKey('gpt-4o', 'key-1'), 1 << 1],
            [grantKey('gpt-4o', 'key-2'), 1 << 2],
            [grantKey('claude', 'key-1'), 1 << 3],
        ]);
        const next = inheritChannelGrantsForNewKey(
            ['gpt-4o', 'claude'],
            [{ name: 'key-1' }, { name: 'key-2' }],
            existing,
            'key-3',
        );
        expect(next.get(grantKey('gpt-4o', 'key-3'))).toBe((1 << 1) | (1 << 2));
        expect(next.get(grantKey('claude', 'key-3'))).toBe(1 << 3);
    });

    it('OpenDesign 预设与 probe_token / probe_account_id 往返无损', () => {
        const detail = baseChannel({
            key_rotation_strategy: 'quota_balance',
            balance_probe_preset: 'opendesign',
            balance_probe_url: 'https://amr-api.open-design.ai',
            balance_probe_interval_minutes: 10,
            keys: [
                {
                    name: 'od-1',
                    key: 'sk-amr-1',
                    probe_token: 'ctrl••••abcd',
                    probe_account_id: 'ws_alpha',
                    enabled: true,
                    probed_balance: 800,
                    probed_limit: 1000,
                    probed_currency: 'CREDITS',
                    probed_reset_at: '2026-12-14T12:00:00Z',
                    probed_detail: 'Plan:pro · 5h 80%',
                },
            ],
        });
        const state = fromChannel(detail);
        expect(state.balance_probe_preset).toBe('opendesign');
        expect(state.keys[0].probe_token).toBe('ctrl••••abcd');
        expect(state.keys[0].probe_account_id).toBe('ws_alpha');
        expect(state.keys[0].probed_detail).toBe('Plan:pro · 5h 80%');

        const submitted = toChannelDetail(state, 39);
        expect(submitted.balance_probe_preset).toBe('opendesign');
        expect(submitted.keys[0].probe_token).toBe('ctrl••••abcd');
        expect(submitted.keys[0].probe_account_id).toBe('ws_alpha');
    });
});

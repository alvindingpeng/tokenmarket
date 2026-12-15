import { describe, expect, it } from 'vitest';
import { CHANNEL_PRESETS } from '@/lib/channel-presets';
import { channelSaveBlockers, emptyFormState, fromChannel, hasPluginConnectionOverrides, toChannelConfig, toChannelDetail } from './state';
import type { ChannelDetail } from '@/api/channel';

describe('DialectPlugin 渠道配置与状态契约', () => {
    it('渠道预设包含 Magpie 插件供应商预设', () => {
        const preset = CHANNEL_PRESETS.find((p) => p.id === 'plugin');
        expect(preset).toBeDefined();
        expect(preset?.dialect).toBe('plugin');
        expect(preset?.model_auto_add).toBe(true);
    });

    it('插件渠道保留 sub_platform 且免除必填 base_url / keys / models', () => {
        const blockersMissingProvider = channelSaveBlockers(
            { ...emptyFormState, name: 'OD Plugin', dialect: 'plugin', sub_platform: '' },
            { sparkOnly: () => false },
        );
        expect(blockersMissingProvider).toEqual([{ reason: 'sub_platform' }]);

        const blockersReady = channelSaveBlockers(
            { ...emptyFormState, name: 'OD Plugin', dialect: 'plugin', sub_platform: 'opendesign' },
            { sparkOnly: () => false },
        );
        expect(blockersReady).toEqual([]);
    });

    it('插件渠道配置读写与提交往返保留 sub_platform', () => {
        const state = fromChannel({
            id: 42,
            name: 'ZCode Plugin',
            dialect: 'plugin',
            sub_platform: 'zcode',
            enabled: true,
            base_url: '',
            openai_chat_completion_path: '/v1/chat/completions',
            openai_response_path: '/v1/responses',
            anthropic_message_path: '/v1/messages',
            keys: [],
            egresses: [],
            models: [],
            grants: [],
            proxy: false,
            custom_header: [],
            param_override: '',
            channel_proxy: '',
            match_regex: '',
            model_auto_add: true,
        } as unknown as ChannelDetail);

        expect(state.dialect).toBe('plugin');
        expect(state.sub_platform).toBe('zcode');
        expect(toChannelConfig(state).sub_platform).toBe('zcode');
        expect(toChannelDetail(state, 42).dialect).toBe('plugin');
        expect(toChannelDetail(state, 42).sub_platform).toBe('zcode');
    });

    it('插件渠道默认折叠高级覆盖区，仅在手动覆盖地址或路径时展开', () => {
        expect(hasPluginConnectionOverrides({ ...emptyFormState, dialect: 'plugin', sub_platform: 'muse' })).toBe(false);
        expect(hasPluginConnectionOverrides({ ...emptyFormState, dialect: 'plugin', base_url: 'https://proxy.example.com' })).toBe(true);
        expect(hasPluginConnectionOverrides({ ...emptyFormState, dialect: 'plugin', openai_chat_completion_path: '/custom/chat' })).toBe(true);
    });
});

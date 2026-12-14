import type { ComponentType } from 'react';
import type { SvgIconProps } from '@thesvg/react';
import NewAPIIcon from '@thesvg/react/new-api';
import OpenAIIcon from '@thesvg/react/openai-chatgpt';
import AnthropicIcon from '@thesvg/react/anthropic';
import VolcengineIcon from '@thesvg/react/volcengine';
import DeepSeekIcon from '@thesvg/react/deepseek';
import OpenRouterIcon from '@thesvg/react/openrouter';
import GroqIcon from '@thesvg/react/groq';
import QwenIcon from '@thesvg/react/qwen';
import MoonshotIcon from '@thesvg/react/moonshot-ai';
import ZhipuIcon from '@thesvg/react/zhipu';
import IflytekIcon from '@thesvg/react/iflytekcloud';
import XAIIcon from '@thesvg/react/xai-grok';
import SiliconFlowIcon from '@thesvg/react/siliconcloud-siliconflow';
import AzureIcon from '@thesvg/react/azure-azure-openai';
import { Brain, Blocks } from 'lucide-react';
import type { Dialect } from '@/api/channel';
import type { Locale } from '@/stores/setting';

// ChannelPreset 是服务商的地址, 路径与方言预填模板。
// 地址与路径只在前端存在, 不落库: 这些服务商对后端没有区别, 只是地址和路径不同。
// 方言随模板给出: 它表达的是该服务商在标准协议之上的差异, 属于服务商固有属性, 由用户另选没有意义。
export type ChannelPreset = {
    id: string;
    label: string;
    Icon: ComponentType<SvgIconProps>;
    iconClassName?: string; // 单色图标在深色主题下需反色。
    description: Record<Locale, string>; // 模板在不同界面语言下的说明。
    dialect: Dialect;
    /**
     * sub_platform 只对订阅渠道有意义: 它决定后端按哪个平台的描述补地址与方言。
     * 普通模板不给(undefined), 订阅模板给出平台 id。
     */
    sub_platform?: string;
    /**
     * 订阅模板默认打开后台自动添加: 它的模型只能登录后从平台同步, 手工填不了,
     * 不打开就永远拉不到模型(预设文案承诺的"自动同步"落空)。
     */
    model_auto_add?: boolean;
    base_url: string;
    openai_chat_completion_path: string;
    openai_response_path: string;
    anthropic_message_path: string;
};

// 默认协议路径, 与后端 DDL 默认值一致。
const CHAT = '/v1/chat/completions';
const RESP = '/v1/responses';
const ANTH = '/v1/messages';

export const CHANNEL_PRESETS: ChannelPreset[] = [
    {
        id: 'newapi', label: 'New API', Icon: NewAPIIcon,
        description: {
            zh_hans: '兼容多种模型服务商的统一接口', zh_hant: '兼容多種模型服務商的統一介面', en: 'Unified API compatible with multiple model providers',
        },
        dialect: 'generic',
        base_url: '',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: ANTH,
    },
    {
        id: 'openai', label: 'OpenAI', Icon: OpenAIIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: 'OpenAI 官方 API', zh_hant: 'OpenAI 官方 API', en: 'Official OpenAI API',
        },
        dialect: 'generic',
        base_url: 'https://api.openai.com',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: ANTH,
    },
    {
        id: 'anthropic', label: 'Anthropic', Icon: AnthropicIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: 'Anthropic 官方 API', zh_hant: 'Anthropic 官方 API', en: 'Official Anthropic API',
        },
        dialect: 'generic',
        base_url: 'https://api.anthropic.com',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: ANTH,
    },
    {
        id: 'volcengine', label: '火山方舟', Icon: VolcengineIcon,
        description: {
            zh_hans: '火山引擎大模型服务平台', zh_hant: '火山引擎大模型服務平台', en: 'Volcengine Ark model service',
        },
        dialect: 'generic',
        base_url: 'https://ark.cn-beijing.volces.com',
        openai_chat_completion_path: '/api/v3/chat/completions', openai_response_path: '/api/v3/responses', anthropic_message_path: '/api/compatible/v1/messages',
    },
    {
        id: 'volcengine-coding-plan', label: '火山方舟 Coding Plan', Icon: VolcengineIcon,
        description: {
            zh_hans: '火山方舟编程套餐 API', zh_hant: '火山方舟編程套餐 API', en: 'Volcengine Ark Coding Plan API',
        },
        dialect: 'generic',
        base_url: 'https://ark.cn-beijing.volces.com',
        openai_chat_completion_path: '/api/coding/v3/chat/completions', openai_response_path: '/api/coding/v3/responses', anthropic_message_path: '/api/coding/v1/messages',
    },
    {
        id: 'deepseek', label: 'DeepSeek', Icon: DeepSeekIcon,
        description: {
            zh_hans: 'DeepSeek 官方 API', zh_hant: 'DeepSeek 官方 API', en: 'Official DeepSeek API',
        },
        dialect: 'generic',
        base_url: 'https://api.deepseek.com',
        openai_chat_completion_path: '/chat/completions', openai_response_path: '/responses', anthropic_message_path: '/anthropic/v1/messages',
    },
    {
        id: 'openrouter', label: 'OpenRouter', Icon: OpenRouterIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: '统一访问多种模型', zh_hant: '統一存取多種模型', en: 'Unified access to multiple models',
        },
        dialect: 'generic',
        base_url: 'https://openrouter.ai/api',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: ANTH,
    },
    {
        id: 'groq', label: 'Groq', Icon: GroqIcon,
        description: {
            zh_hans: '高速推理 API', zh_hant: '高速推理 API', en: 'High-speed inference API',
        },
        dialect: 'generic',
        base_url: 'https://api.groq.com/openai',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: ANTH,
    },
    {
        id: 'dashscope', label: '通义千问', Icon: QwenIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: '阿里云通义千问 API', zh_hant: '阿里雲通義千問 API', en: 'Alibaba Cloud Qwen API',
        },
        dialect: 'generic',
        base_url: 'https://dashscope.aliyuncs.com',
        openai_chat_completion_path: '/compatible-mode/v1/chat/completions', openai_response_path: '/compatible-mode/v1/responses', anthropic_message_path: '/apps/anthropic/v1/messages',
    },
    {
        id: 'qwen-token-plan', label: '通义千问 Token Plan', Icon: QwenIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: '千问 Token Plan 专属 API', zh_hant: '千問 Token Plan 專屬 API', en: 'Qwen Token Plan API',
        },
        dialect: 'generic',
        base_url: 'https://token-plan.maas.qianwenaiapi.com',
        openai_chat_completion_path: '/compatible-mode/v1/chat/completions', openai_response_path: '/compatible-mode/v1/responses', anthropic_message_path: '/apps/anthropic/v1/messages',
    },
    {
        id: 'moonshot', label: 'Moonshot', Icon: MoonshotIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: '月之暗面 Kimi API', zh_hant: '月之暗面 Kimi API', en: 'Moonshot Kimi API',
        },
        dialect: 'generic',
        base_url: 'https://api.moonshot.cn',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: '/anthropic/v1/messages',
    },
    {
        id: 'kimi-code', label: 'Kimi Code', Icon: MoonshotIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: 'Kimi Code 会员订阅 API', zh_hant: 'Kimi Code 會員訂閱 API', en: 'Kimi Code subscription API',
        },
        dialect: 'generic',
        base_url: 'https://api.kimi.com',
        openai_chat_completion_path: '/coding/v1/chat/completions', openai_response_path: '/coding/v1/responses', anthropic_message_path: '/coding/v1/messages',
    },
    {
        id: 'zhipu', label: '智谱 GLM', Icon: ZhipuIcon,
        description: {
            zh_hans: '智谱 AI 大模型 API', zh_hant: '智譜 AI 大模型 API', en: 'Zhipu AI GLM API',
        },
        dialect: 'generic',
        base_url: 'https://open.bigmodel.cn',
        openai_chat_completion_path: '/api/paas/v4/chat/completions', openai_response_path: '/api/v1/responses', anthropic_message_path: '/api/anthropic/v1/messages',
    },
    {
        id: 'glm-coding-plan', label: '智谱 GLM Coding Plan', Icon: ZhipuIcon,
        description: {
            zh_hans: '智谱 GLM 编程套餐 API', zh_hant: '智譜 GLM 編程套餐 API', en: 'Zhipu GLM Coding Plan API',
        },
        dialect: 'generic',
        base_url: 'https://open.bigmodel.cn',
        openai_chat_completion_path: '/api/coding/paas/v4/chat/completions', openai_response_path: '/api/v1/responses', anthropic_message_path: '/api/anthropic/v1/messages',
    },
    {
        id: 'xunfei', label: '讯飞 Spark', Icon: IflytekIcon,
        description: {
            zh_hans: 'MaaS HTTP 密码鉴权(Key=ak- 开头), Chat/Responses/Anthropic 三接口, 可选原生 WebSocket',
            zh_hant: 'MaaS HTTP 密碼鑒權(Key=ak- 開頭), Chat/Responses/Anthropic 三接口, 可選原生 WebSocket',
            en: 'MaaS HTTP password auth (Key starts with ak-), Chat/Responses/Anthropic endpoints, optional native WebSocket',
        },
        dialect: 'xunfei',
        // 讯飞 MaaS 是三协议网关(线上实测三接口均以 HTTP 密码的 Bearer 通过):
        // chat=/v2/chat/completions, responses=/v1/responses, anthropic=/anthropic/v1/messages, 密码为 ak- 开头的 API 密码;
        // 若改用 APIKey/APISecret 的 V2 签名鉴权, 填 API Secret 后自动启用签名; 经典开放平台(spark-api-open.xf-yun.com)只认 Bearer APIPassword。
        // 讯飞没有 Responses/Anthropic 接口, 这两项留空且讯飞渠道的连接页不显示;
        // 原生 WebSocket 由授权矩阵的 Spark 列启用(MaaS 端点固定 /v1.1/chat, 开放平台按 Domain 生成版本路径)。
        base_url: 'https://maas-api.cn-huabei-1.xf-yun.com',
        openai_chat_completion_path: '/v2/chat/completions', openai_response_path: '/v1/responses', anthropic_message_path: '/anthropic/v1/messages',
    },
    {
        id: 'xai', label: 'xAI', Icon: XAIIcon, iconClassName: 'brightness-0 dark:invert',
        description: {
            zh_hans: 'xAI Grok API', zh_hant: 'xAI Grok API', en: 'xAI Grok API',
        },
        dialect: 'generic',
        base_url: 'https://api.x.ai',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: ANTH,
    },
    {
        id: 'siliconflow', label: 'SiliconFlow', Icon: SiliconFlowIcon,
        description: {
            zh_hans: '硅基流动模型 API', zh_hant: '矽基流動模型 API', en: 'SiliconFlow model API',
        },
        dialect: 'generic',
        base_url: 'https://api.siliconflow.cn',
        openai_chat_completion_path: CHAT, openai_response_path: RESP, anthropic_message_path: ANTH,
    },
    {
        id: 'azure', label: 'Azure OpenAI', Icon: AzureIcon,
        description: {
            zh_hans: 'Azure 托管的 OpenAI API', zh_hant: 'Azure 託管的 OpenAI API', en: 'Azure-hosted OpenAI API',
        },
        dialect: 'generic',
        base_url: '',
        openai_chat_completion_path: '/openai/v1/chat/completions', openai_response_path: '/openai/v1/responses', anthropic_message_path: ANTH,
    },
    {
        id: 'gemini-cli', label: 'Gemini CLI', Icon: Brain,
        description: {
            zh_hans: 'Gemini CLI 订阅渠道（Antigravity 路径），需配置代理与可选 GCP Project', zh_hant: 'Gemini CLI 訂閱渠道（Antigravity 路徑），需配置代理與可選 GCP Project', en: 'Gemini CLI subscription channel (Antigravity path), requires proxy and optional GCP Project',
        },
        dialect: 'gemini_cli',
        base_url: 'https://daily-cloudcode-pa.googleapis.com',
        openai_chat_completion_path: '/v1/chat/completions', openai_response_path: '/v1/responses', anthropic_message_path: '/v1/messages',
    },
    {
        // 订阅渠道模板: 地址留空, 由后端按平台描述补 —— 前端抄一份默认地址会在后端改端点时
        // 悄悄过期, 而渠道看起来一切正常。
        id: 'subscription', label: 'Subscription', Icon: Brain,
        description: {
            zh_hans: '不填调用信息: 选平台后登录账号, 模型与价格自动同步',
            zh_hant: '不填呼叫資訊: 選平台後登入帳號, 模型與價格自動同步',
            en: 'No call config to fill: pick a platform, sign in, models and pricing sync automatically',
        },
        dialect: 'subscription',
        sub_platform: 'gemini',
        base_url: '',
        // 订阅渠道的模型只能登录后从平台拿到, 手工填不了。默认打开自动添加,
        // 登录/导入账号后自动并入模型和价格 —— 否则预设文案承诺的"自动同步"是空话。
        model_auto_add: true,
        openai_chat_completion_path: '/v1/chat/completions', openai_response_path: '/v1/responses', anthropic_message_path: '/v1/messages',
    },
    {
        id: 'plugin', label: 'Magpie 插件供应商', Icon: Blocks,
        description: {
            zh_hans: '接入已安装的 Magpie Provider 插件，支持一键设备登录、自动续期与订阅额度轮询',
            zh_hant: '接入已安裝的 Magpie Provider 外掛，支援一鍵裝置登入、自動續期與訂閱額度輪詢',
            en: 'Connect an installed Magpie provider plugin with guided sign-in, token refresh, and quota-balanced rotation',
        },
        dialect: 'plugin',
        sub_platform: '',
        base_url: '',
        model_auto_add: true,
        openai_chat_completion_path: '/v1/chat/completions', openai_response_path: '/v1/responses', anthropic_message_path: '/v1/messages',
    },
];

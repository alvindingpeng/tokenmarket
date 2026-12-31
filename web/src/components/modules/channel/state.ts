import type {
    BalanceProbePreset,
    ChannelDetail,
    ChannelKey,
    KeyRotationStrategy,
    QuotaUnit,
    QuotaWindow,
} from '@/api/channel';

// ChannelFormState 是渠道表单的全部可编辑内容。
// 全按名称组织而不存主键: 后端凭据与模型都按名称匹配增删改, 而新建渠道和新加模型时主键尚不存在。
export type ChannelFormState = {
    name: string;
    dialect: ChannelDetail['dialect'];
    /**
     * sub_platform 是订阅渠道的平台标识。只有 dialect === 'subscription' 时有意义：
     * 后端据此按平台描述补方言与地址，所以填了它就不必再填地址。
     */
    sub_platform: string;
    /**
     * channel_id 是已保存渠道的主键, 新建时为 0。
     * 刷新已保存的凭据时用于引用渠道。
     */
    channel_id: number;
    base_url: string;
    enabled: boolean;
    max_concurrency: number;
    channel_group_ids: number[];
    proxy: boolean;
    openai_chat_completion_path: string;
    openai_response_path: string;
    anthropic_message_path: string;
    /**
     * openai_video_base_path 是视频协议的基路径: 转换器在它后面自行追加 /videos 与 /videos/{id}
     * (见 internal/relay/channel.go), 所以这里填 /v1 而不是 /v1/videos。
     * 空串有确切含义 —— 视频挂在域名根下(后端 TrimSuffix('/') 之后就是空) —— 不是"未填",
     * 故 fromChannel 只把**缺省**归一为 /v1, 空串原样保留; 提交侧见 toChannelConfig。
     */
    openai_video_base_path: string;
    /** GCP Project ID for gemini_cli dialect (optional, auto-assigned for personal accounts). */
    gemini_project?: string;
    keys: {
        name: string;
        savedName?: string; // 探测时引用库里的原名，表单里尚未保存的改名不影响查找。
        key: string; // 上游访问凭据; 讯飞渠道用它承载 API Key; 账号凭据承载整包账号 JSON。
        // 讯飞星火专用(dialect=xunfei 才填写); 读侧可能缺省, 归一为空串, 写侧恒带三项。
        app_id: string;
        api_secret: string;
        domain: string;
        enabled: boolean;
        priority?: number;
        // Per-key control-plane balance probe credentials.
        probe_token?: string;
        probe_account_id?: string;
        // Per-key subscription quota guard configuration.
        quota_unit?: QuotaUnit;
        quota_window?: QuotaWindow;
        quota_limit?: number;
        quota_guard_percent?: number;
        quota_used_offset?: number;
        quota_anchor_at?: string | null;
        quota_strict?: boolean;
        quota_secondary_window?: QuotaWindow;
        quota_secondary_limit?: number;
        quota_secondary_used_offset?: number;
        // Read-only runtime probed balance fields.
        probed_balance?: number | null;
        probed_limit?: number | null;
        probed_used?: number | null;
        probed_currency?: string;
        probed_at?: string | null;
        probed_reset_at?: string | null;
        probed_detail?: string;
        probed_error?: string;
        // 以下字段只用于界面展示, 提交时不带。
        //
        // 为什么留在表单状态里: 凭据列表要显示"这是哪个平台、到期没有", 而这份数据是
        // 随渠道详情一起读回来的。若在 fromChannel 里丢掉, 列表就只能退回显示掩码 JSON ——
        // 而账号凭据的掩码 JSON 是 '{"' 开头的一串随机字符, 认不出是哪个账号。
        //
        // 提交时为什么不带: 后端 syncChannelKeys 只按 key/app_id/api_secret/domain/enabled
        // 五个字段比对与更新, 账号元数据列在中途不会被覆盖; 显式不带可以避免
        // "把展示字段当编辑字段"的误读。
        // 类型直接借 ChannelKey 的同名字段, 不再抄一份联合类型:
        // 抄一份的代价是后端加了平台之后两处都要改, 而漏改的那处只在渲染时才暴露。
        account_kind?: ChannelKey['account_kind'];
        account_platform?: ChannelKey['account_platform'];
        account_email?: string;
        token_expires_at?: string;
        token_refresh_at?: string;
        disabled_until?: string | null;
    }[];
    // 出口池按名称组织, 与凭据一致: 后端同样按名称增删改, 新建渠道时主键尚不存在。
    egresses: { name: string; kind: ChannelDetail['egresses'][number]['kind']; url: string; region: string; weight: number; enabled: boolean }[];
    models: string[];
    model_contexts?: ChannelDetail['model_contexts'];
    grants: Map<string, number>; // 键为 grantKey(模型名, 凭据名), 值为 Protocol 位掩码。
    custom_header: ChannelDetail['custom_header'];
    channel_proxy: string;
    param_override: string;
    match_regex: string;
    model_auto_add: boolean;
    markup_ratio: string; // 表单里以字符串承载, 空串 = 跟随全局; 提交时解析。
    /**
     * key_rotation_strategy 是同一渠道内多份凭据的挑选方式。
     * 表单里恒有值而不像 markup_ratio 那样用空串表达"继承": 后端列有 NOT NULL 默认值
     * 'roundrobin', 读侧缺省时按它归一, 所以界面上不必再造一个"未设置"态
     * —— 三选一的选择器比"三选一 + 一个未设置"更少歧义。
     */
    key_rotation_strategy: KeyRotationStrategy;
    balance_probe_preset: BalanceProbePreset;
    balance_probe_url: string;
    balance_probe_path: string;
    balance_probe_limit_path: string;
    balance_probe_used_path: string;
    balance_probe_scale: number;
    balance_probe_interval_minutes: number;
};

// grantKey 生成授权在状态里的键; 分隔符取 \0, 模型名与凭据名都不会含它。
export function grantKey(modelName: string, keyName: string) {
    return `${modelName}\0${keyName}`;
}

/**
 * normalizeKeyRotationStrategy 将历史 legacy 值 grant_pool_roundrobin 归一为 roundrobin，
 * 保留 roundrobin / random / failover / quota_balance 四种策略。
 */
export function normalizeKeyRotationStrategy(strategy?: KeyRotationStrategy): KeyRotationStrategy {
    if (strategy === 'random' || strategy === 'failover' || strategy === 'quota_balance') {
        return strategy;
    }
    return 'roundrobin';
}

/**
 * inheritChannelGrantsForNewKey 为新添加的 Key 自动继承当前渠道已有模型的协议授权（按已有 Key 协议位并集），
 * 新增 Key 后无需手动逐个模型重新勾选授权即可直接加入渠道内部轮询池。
 */
export function inheritChannelGrantsForNewKey(
    models: string[],
    existingKeys: { name: string }[],
    existingGrants: Map<string, number>,
    newKeyName: string,
): Map<string, number> {
    const grants = new Map(existingGrants);
    if (!newKeyName || models.length === 0 || existingKeys.length === 0) {
        return grants;
    }
    for (const modelName of models) {
        let union = 0;
        for (const k of existingKeys) {
            if (k.name === newKeyName) continue;
            union |= grants.get(grantKey(modelName, k.name)) ?? 0;
        }
        if (union !== 0 && !grants.has(grantKey(modelName, newKeyName))) {
            grants.set(grantKey(modelName, newKeyName), union);
        }
    }
    return grants;
}

export const emptyFormState: ChannelFormState = {
    name: '',
    dialect: 'generic',
    sub_platform: '',
    channel_id: 0,
    base_url: '',
    enabled: true,
    max_concurrency: 0,
    channel_group_ids: [],
    proxy: false,
    openai_chat_completion_path: '/v1/chat/completions',
    openai_response_path: '/v1/responses',
    anthropic_message_path: '/v1/messages',
    // 与后端列默认值(gorm default:/v1)一致: 首开看到的就是实际会生效的那个值。
    openai_video_base_path: '/v1',
    gemini_project: '',
    keys: [],
    egresses: [],
    models: [],
    grants: new Map(),
    custom_header: [],
    channel_proxy: '',
    param_override: '',
    match_regex: '',
    model_auto_add: false,
    markup_ratio: '',
    // 默认值与后端列默认值一致: 界面首开看到的就是"实际会生效的那个", 不是空。
    key_rotation_strategy: 'roundrobin',
    balance_probe_preset: '',
    balance_probe_url: '',
    balance_probe_path: '',
    balance_probe_limit_path: '',
    balance_probe_used_path: '',
    balance_probe_scale: 0,
    balance_probe_interval_minutes: 0,
};

/**
 * hasPluginConnectionOverrides 判断插件渠道是否手动覆盖了上游地址或协议路径。
 * 绝大多数插件渠道直接由插件动态接管地址与请求，默认折叠高级覆盖区以减少干扰；
 * 若管理员已填过自定义反代地址或自定义路径，则自动展开以便查看修改。
 */
export function hasPluginConnectionOverrides(state: ChannelFormState): boolean {
    if (state.base_url.trim() !== '') return true;
    return (
        state.openai_chat_completion_path !== emptyFormState.openai_chat_completion_path ||
        state.openai_response_path !== emptyFormState.openai_response_path ||
        state.anthropic_message_path !== emptyFormState.anthropic_message_path ||
        state.openai_video_base_path !== emptyFormState.openai_video_base_path
    );
}

// fromChannel 把渠道完整配置还原为表单状态; 授权读写都按名称, 直接建索引即可。
export function fromChannel(channel: ChannelDetail): ChannelFormState {
    return {
        name: channel.name,
        dialect: channel.dialect,
        // 读侧可能缺省(历史渠道没有这个列), 归一为空串。
        sub_platform: channel.sub_platform ?? '',
        channel_id: channel.id,
        base_url: channel.base_url,
        enabled: channel.enabled,
        max_concurrency: channel.max_concurrency ?? 0,
        channel_group_ids: channel.channel_group_ids ? [...channel.channel_group_ids] : [],
        proxy: channel.proxy,
        openai_chat_completion_path: channel.openai_chat_completion_path,
        openai_response_path: channel.openai_response_path,
        anthropic_message_path: channel.anthropic_message_path,
        // 只把**缺省**归一为 /v1: 历史渠道没有这一列。空串是"视频挂域名根下"的既有配置,
        // 若一并归一成 /v1, 这条渠道下次保存就会被人不知情地挪到 /v1 —— 静默改动线上转发路径。
        openai_video_base_path: channel.openai_video_base_path ?? '/v1',
        gemini_project: channel.gemini_project ?? '',
        // 讯飞三项读侧可能缺省, 归一为空串: 表单里处处少判一次 undefined。
        keys: channel.keys.map(({ name, key, enabled, priority, app_id, api_secret, domain,
            probe_token, probe_account_id,
            quota_unit, quota_window, quota_limit, quota_guard_percent, quota_used_offset,
            quota_anchor_at, quota_strict, quota_secondary_window, quota_secondary_limit, quota_secondary_used_offset,
            probed_balance, probed_limit, probed_used, probed_currency, probed_at, probed_reset_at, probed_detail, probed_error,
            account_kind, account_platform, account_email, token_expires_at, token_refresh_at, disabled_until }) => ({
            name, savedName: name, key, enabled,
            priority: priority ?? 0,
            app_id: app_id ?? '', api_secret: api_secret ?? '', domain: domain ?? '',
            probe_token: probe_token ?? '',
            probe_account_id: probe_account_id ?? '',
            quota_unit: quota_unit ?? 'usd',
            quota_window: quota_window ?? '5h',
            quota_limit: quota_limit ?? 0,
            quota_guard_percent: quota_guard_percent && quota_guard_percent > 0 ? quota_guard_percent : 95,
            quota_used_offset: quota_used_offset ?? 0,
            quota_anchor_at: quota_anchor_at ?? null,
            quota_strict: quota_strict ?? true,
            quota_secondary_window: quota_secondary_window ?? '',
            quota_secondary_limit: quota_secondary_limit ?? 0,
            quota_secondary_used_offset: quota_secondary_used_offset ?? 0,
            probed_balance,
            probed_limit,
            probed_used,
            probed_currency,
            probed_at,
            probed_reset_at,
            probed_detail,
            probed_error,
            // 账号元数据原样带过来供列表展示(见 ChannelFormState.keys 的说明)。
            account_kind, account_platform, account_email, token_expires_at, token_refresh_at, disabled_until,
        })),
        // 后端承诺 egresses 恒为数组; 老库没有出口时就是空数组。
        egresses: (channel.egresses ?? []).map(({ name, kind, url, region, weight, enabled }) => ({ name, kind, url, region, weight, enabled })),
        models: [...channel.models],
        model_contexts: channel.model_contexts,
        grants: new Map(channel.grants.map((g) => [grantKey(g.model_name, g.key_name), g.protocols])),
        custom_header: channel.custom_header,
        channel_proxy: channel.channel_proxy,
        param_override: channel.param_override,
        match_regex: channel.match_regex,
        model_auto_add: channel.model_auto_add,
        markup_ratio: channel.markup_ratio !== undefined && channel.markup_ratio >= 0 ? String(channel.markup_ratio) : '',
        // 读侧缺省时回落到 roundrobin，兼容历史 grant_pool_roundrobin 亦归一为 roundrobin。
        key_rotation_strategy: normalizeKeyRotationStrategy(channel.key_rotation_strategy),
        balance_probe_preset: channel.balance_probe_preset ?? '',
        balance_probe_url: channel.balance_probe_url ?? '',
        balance_probe_path: channel.balance_probe_path ?? '',
        balance_probe_limit_path: channel.balance_probe_limit_path ?? '',
        balance_probe_used_path: channel.balance_probe_used_path ?? '',
        balance_probe_scale: channel.balance_probe_scale ?? 0,
        balance_probe_interval_minutes: channel.balance_probe_interval_minutes ?? 0,
    };
}

// toChannelConfig 生成渠道自身的配置字段, 提交与探测共用。
// 探测只用得上其中的地址, 路径, 代理与过滤表达式, 但必须与保存后生效的完全一致, 故由同一处给出。
export function toChannelConfig(state: ChannelFormState) {
    return {
        name: state.name.trim(),
        dialect: state.dialect,
        // 非订阅且非插件渠道恒发空串: 后端对"非订阅方言带平台名"是硬报错,
        // 发空串保证切换方言时不会残留旧平台名把保存卡死。
        sub_platform: (state.dialect === 'subscription' || state.dialect === 'plugin') ? state.sub_platform.trim() : '',
        enabled: state.enabled,
        max_concurrency: Math.max(0, Math.floor(Number(state.max_concurrency) || 0)),
        base_url: state.base_url.trim(),
        openai_chat_completion_path: state.openai_chat_completion_path.trim(),
        openai_response_path: state.openai_response_path.trim(),
        anthropic_message_path: state.anthropic_message_path.trim(),
        // 恒带值提交: 后端列 NOT NULL 且保存时做归一, 少带一项会被当作"未填"而回落到 /v1,
        // 把用户配好的 /v2 悄悄改回默认值。
        //
        // 空串在这里是**有含义**的(视频挂域名根下), 而后端 normalizedPath 把空串当"未填"填成 /v1;
        // 所以空串必须提交成 "/" —— 它经后端 TrimSuffix('/') 之后正好落回空串, 原值因此不丢。
        // 反过来若把空串直接提交, 一条原本挂根路径的渠道会在下次保存时被挪到 /v1。
        // 前端**不**自己做 TrimSuffix: 那是后端的归一职责(它还要处理只填 "/" 的情况), 两边都做会漂。
        openai_video_base_path: state.openai_video_base_path.trim() === '' ? '/' : state.openai_video_base_path.trim(),
        proxy: state.proxy,
        custom_header: state.custom_header.filter((h) => h.header_key.trim() && h.header_value !== ''),
        channel_proxy: state.channel_proxy.trim(),
        param_override: state.param_override.trim(),
        match_regex: state.match_regex.trim(),
        model_auto_add: state.model_auto_add,
        // 空 = 跟随全局(-1); 非法输入按跟随全局处理, 后端对 >10 再做一次硬校验。
        markup_ratio: (() => {
            const parsed = Number(state.markup_ratio.trim());
            return Number.isFinite(parsed) && parsed >= 0 ? parsed : -1;
        })(),
        // 恒带值提交: 后端列 NOT NULL, 缺省提交会被当作空串覆盖掉现有策略。
        // 落库侧由 channelConfigUpdateColumns 从 model.ChannelConfig 的 schema 派生列集合保证,
        // 不再手抄白名单 —— 手抄漏一列既不报错也不回滚, 表现为"保存成功但这一项不生效"。
        key_rotation_strategy: state.key_rotation_strategy,
        balance_probe_preset: state.balance_probe_preset,
        balance_probe_url: state.balance_probe_url.trim(),
        balance_probe_path: state.balance_probe_path.trim(),
        balance_probe_limit_path: state.balance_probe_limit_path.trim(),
        balance_probe_used_path: state.balance_probe_used_path.trim(),
        balance_probe_scale: state.balance_probe_scale,
        balance_probe_interval_minutes: state.balance_probe_interval_minutes,
    };
}

// toChannelDetail 把表单状态还原为提交用的完整配置; 创建时 id 取 0, 由后端分配。
// 读写同构, 提交即全量: 无需与原渠道逐字段比对, 表单本就一次给出完整配置。
// 协议位为空的条目不是授权, 在此丢弃。
export function toChannelDetail(state: ChannelFormState, id: number): ChannelDetail {
    return {
        ...toChannelConfig(state),
        id,
        channel_group_ids: [...state.channel_group_ids],
        gemini_project: state.gemini_project?.trim() || undefined,
        // 讯飞三项写侧恒带, 与读侧的可能缺省相反: 后端整体替换凭据, 少带一项会被当作清空。
        keys: state.keys.map(({
            name, key, enabled, priority, app_id, api_secret, domain,
            probe_token, probe_account_id,
            quota_unit, quota_window, quota_limit, quota_guard_percent, quota_used_offset,
            quota_anchor_at, quota_strict, quota_secondary_window, quota_secondary_limit, quota_secondary_used_offset,
        }) => ({
            name: name.trim(), key: key.trim(), enabled, priority: priority ?? 0,
            app_id: app_id.trim(), api_secret: api_secret.trim(), domain: domain.trim(),
            probe_token: probe_token?.trim() ?? '',
            probe_account_id: probe_account_id?.trim() ?? '',
            quota_unit,
            quota_window,
            quota_limit,
            quota_guard_percent,
            quota_used_offset,
            quota_anchor_at,
            quota_strict,
            quota_secondary_window,
            quota_secondary_limit,
            quota_secondary_used_offset,
        })),
        // 出口不带主键提交: 后端按名称匹配, 主键由它自己维护, 换 ID 会让历史成绩对不上。
        egresses: state.egresses.map(({ name, kind, url, region, weight, enabled }) => ({
            id: 0, // 提交不带主键: 后端按名称匹配已有出口, 主键由它维护。
            name: name.trim(),
            kind,
            url: kind === 'direct' ? '' : url.trim(),
            region: region.trim(),
            weight,
            enabled,
        })),
        models: [...state.models],
        grants: [...state.grants]
            .filter(([, protocols]) => protocols !== 0)
            .map(([mapKey, protocols]) => {
                const [model_name, key_name] = mapKey.split('\0');
                return { model_name, key_name, protocols };
            }),
    };
}

// SaveBlocker 是"还不能保存"的一条原因; reason 供界面映射文案, name 标出是哪条凭据。
export type SaveBlocker = {
	reason: 'name' | 'sub_platform' | 'base_url' | 'paths' | 'no_keys' | 'key_secret' | 'spark_creds' | 'no_models';
	name?: string;
};
// channelSaveBlockers 推导"保存按钮为什么点不动"。
//
// 抽成纯函数是为了能测: 这些判断此前只活在组件里, 只能靠手点按钮验证,
// 而"订阅渠道不该要求模型与凭据"这类规则一旦回退, 手点也未必发现
// (界面只显示缺项列表, 看不出哪一条本不该存在)。
//
// 返回值是缺项的原因标识, 空数组表示可以保存。
export function channelSaveBlockers(
	state: ChannelFormState,
	helpers: {
		sparkOnly: (protocols: number) => boolean;
	}
): SaveBlocker[] {
	const blockers: SaveBlocker[] = [];
	if (state.name.trim() === '') blockers.push({ reason: 'name' });
	// 订阅与插件渠道的调用信息由平台/插件提供, 地址不强制手填; 插件渠道须选定插件供应商。
	const isSubscription = state.dialect === 'subscription';
	const isPlugin = state.dialect === 'plugin';
	const exemptFromBaseAndEmpty = isSubscription || isPlugin;
	if (isPlugin && state.sub_platform.trim() === '') blockers.push({ reason: 'sub_platform' });
	if (!exemptFromBaseAndEmpty && state.base_url.trim() === '') blockers.push({ reason: 'base_url' });
	// 视频基路径同属"协议路径", 校验口径一致(非空则须以 / 开头)。
	// 空串在这里不算错: 它的含义是"视频挂在域名根下"(见 ChannelFormState.openai_video_base_path),
	// 与后端的归一结果一致 —— 若把空串当"未填"拦下来, 那条渠道一旦被重新保存就再也存不回去。
	if ([state.openai_chat_completion_path, state.openai_response_path, state.anthropic_message_path, state.openai_video_base_path]
		.some((p) => p !== '' && !p.startsWith('/'))) blockers.push({ reason: 'paths' });
	// 订阅/插件渠道的凭据通常登录后导入, 建渠道时必然没有 —— 要求非空会让建渠道永远走不通。
	if (!exemptFromBaseAndEmpty && state.keys.length === 0) blockers.push({ reason: 'no_keys' });
	for (const k of state.keys) {
		if (k.key.trim() === '') blockers.push({ reason: 'key_secret', name: k.name });
		if (state.dialect === 'xunfei') {
			const needsSpark = state.models.some((m) => helpers.sparkOnly(state.grants.get(grantKey(m, k.name)) ?? 0));
			if (needsSpark && (k.app_id.trim() === '' || k.api_secret.trim() === ''))
				blockers.push({ reason: 'spark_creds', name: k.name });
		}
	}
	// 订阅/插件渠道的模型可登录后从平台同步, 建渠道时为空是正常状态。
	if (!exemptFromBaseAndEmpty && state.models.length === 0) blockers.push({ reason: 'no_models' });
	return blockers;
}

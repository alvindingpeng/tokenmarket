import type { GroupMode, GroupRelayConfig } from '@/api/group';

// 灰度分流是叠加在非手动模式之上的一层: 命中的请求先走灰度成员池, 失败后依次切换其他灰度成员, 全部耗尽再回到原模式候选。
// 它不是一个选择模式, 所以既不出现在模式下拉里, 也不由模式预设决定取值 ——
// 切换模式、套用预设都必须原样保留灰度字段(见 preserveCanary)。
export type CanaryConfig = Pick<
    GroupRelayConfig,
    'canary_item_id' | 'canary_item_ids' | 'canary_percent' | 'canary_user_ids' | 'canary_per_request'
>;

// canaryItemIDsOf 合并多选数组 canary_item_ids 与兼容旧字段 canary_item_id, 返回去重后的正整数成员 ID 列表(保持顺序)。
export function canaryItemIDsOf(config?: Partial<CanaryConfig>): number[] {
    const result: number[] = [];
    for (const id of config?.canary_item_ids ?? []) {
        if (Number.isInteger(id) && id > 0 && !result.includes(id)) {
            result.push(id);
        }
    }
    const legacy = config?.canary_item_id ?? 0;
    if (Number.isInteger(legacy) && legacy > 0 && !result.includes(legacy)) {
        result.push(legacy);
    }
    return result;
}

// canaryDefaults 是关闭灰度的取值, 与后端 CanaryActive 的判定一致: 没指定任何成员就没有灰度。
export function canaryDefaults(): CanaryConfig {
    return { canary_item_id: 0, canary_item_ids: [], canary_percent: 0, canary_user_ids: [], canary_per_request: false };
}

// canaryOf 取出配置里的灰度配置, 缺失的值回落到关闭态, 并保持 canary_item_id 与 canary_item_ids[0] 同步。
export function canaryOf(config?: Partial<CanaryConfig>): CanaryConfig {
    const defaults = canaryDefaults();
    const ids = canaryItemIDsOf(config);
    return {
        canary_item_id: ids[0] ?? 0,
        canary_item_ids: ids,
        canary_percent: config?.canary_percent ?? defaults.canary_percent,
        canary_user_ids: config?.canary_user_ids ?? defaults.canary_user_ids,
        canary_per_request: config?.canary_per_request ?? defaults.canary_per_request,
    };
}

// preserveCanary 把旧的灰度配置盖回一份新配置上, 供切换模式/套用预设时复用。
export function preserveCanary(next: GroupRelayConfig, previous: GroupRelayConfig): GroupRelayConfig {
    return { ...next, ...canaryOf(previous) };
}

// canaryChanged 判断灰度配置是否与保存值不同, 供编辑提交时决定要不要带上 relay_config。
// 成员 ID 与用户 ID 均为集合语义: 先后顺序不影响路由结果, 重排一次不该被当成改动而多提交一次。
export function canaryChanged(next: GroupRelayConfig, previous: GroupRelayConfig): boolean {
    const left = canaryOf(next);
    const right = canaryOf(previous);
    return !sameIDs(left.canary_item_ids ?? [], right.canary_item_ids ?? []) ||
        left.canary_percent !== right.canary_percent ||
        left.canary_per_request !== right.canary_per_request ||
        !sameIDs(left.canary_user_ids, right.canary_user_ids);
}

function sameIDs(a: number[], b: number[]): boolean {
    if (a.length !== b.length) return false;
    const sortedA = [...a].sort((x, y) => x - y);
    const sortedB = [...b].sort((x, y) => x - y);
    return sortedA.every((id, index) => id === sortedB[index]);
}

// parseCanaryUserIDs 把「逗号或空格分隔」的用户 ID 输入解析成 number[]。
export function parseCanaryUserIDs(text: string): { ids: number[]; invalid: string[] } {
    const ids: number[] = [];
    const invalid: string[] = [];
    for (const token of text.split(/[\s,，、]+/)) {
        if (!token) continue;
        const value = Number(token);
        if (!Number.isInteger(value) || value <= 0) {
            invalid.push(token);
            continue;
        }
        if (!ids.includes(value)) ids.push(value);
    }
    return { ids, invalid };
}

export function formatCanaryUserIDs(ids: number[]): string {
    return ids.join(', ');
}

// canaryActive 判断灰度当下是否真的会分流, 与后端 CanaryActive 同口径: 至少一个成员且比例非零。
export function canaryActive(config: CanaryConfig): boolean {
    return canaryItemIDsOf(config).length > 0 && config.canary_percent > 0;
}

export function canarySubmitBlocked(mode: GroupMode, userIDsText: string): boolean {
    if (mode === 'manual') return false;
    return parseCanaryUserIDs(userIDsText).invalid.length > 0;
}

// canarySubmitConfig 把输入框里的文本与同步后的多选灰度成员并回提交用的 relay_config。
export function canarySubmitConfig(config: GroupRelayConfig, userIDsText: string): GroupRelayConfig {
    const ids = canaryItemIDsOf(config);
    return {
        ...config,
        canary_item_id: ids[0] ?? 0,
        canary_item_ids: ids,
        canary_user_ids: parseCanaryUserIDs(userIDsText).ids,
    };
}

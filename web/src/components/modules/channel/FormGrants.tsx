import { useState, type Dispatch, type SetStateAction } from 'react';
import { ChevronRight, ChevronsDownUp, ChevronsUpDown, Eraser, FlaskConical, Plus, RefreshCw, Trash2, type LucideIcon } from 'lucide-react';
import { toast } from 'sonner';
import { useTranslations } from 'use-intl';
import { Protocol, useFetchModel } from '@/api/channel';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { IconButton } from '@/components/common/IconButton';
import { ModelRuleEditor } from '@/components/modules/model/RuleEditor';
import { useModelAutoAddRules } from '@/api/model-rule';
import { modelProbeRequest, useModelProbe } from './probe';
import { applyGrantToggle, audioColumnVisible, embeddingColumnVisible, grantColumns, sparkColumnVisible, videoColumnVisible } from './grantColumns';
import { grantKey, type ChannelFormState } from './state';

// GrantCells 渲染一行右侧固定的协议格加一个删除格: chat, response, message, image,
// generic 方言再加 video, 讯飞/订阅按方言再加各自一列。
// 表头, 模型行, 凭据子行的差别只是这一行覆盖的 (模型 × 凭据) 范围与删除动作, 勾选,
// 三态和写入是同一套逻辑, 故三级共用此段, 列宽与对齐也因此天然一致。
// 协议列按渠道方言固定(讯飞/订阅各多一列), 凭据作为模型的子行, 故列数不随凭据数变化。
//
// 列集合与勾选写入由 ./grantColumns 的两条纯函数给出, 不再在本文件里各写一遍:
// 那段逻辑守的正是「已存在的位不许被隐藏」与「取消勾选必须真清位」两条,
// 放在渲染函数里只能靠手点浏览器验证。
function GrantCells({ state, setState, models, keyNames, remove, icon: Icon, tip }: {
    state: ChannelFormState;
    setState: (next: ChannelFormState) => void;
    models: string[]; // 本行覆盖的模型名。
    keyNames: string[]; // 本行覆盖的凭据名。
    remove?: () => void; // 为空表示本行没有删除动作, 末格仍占位以保持列对齐。
    icon: LucideIcon; // 删除格的图标, 表头用橡皮, 模型与凭据行用垃圾桶。
    tip: string; // 删除格的提示, 三级的删除语义不同。
}) {
    // cell 渲染一个协议格: 覆盖范围内全部组合都开为 true, 全关为 false, 其余为半选。
    const cell = (bit: number) => {
        let on = 0;
        for (const modelName of models) {
            for (const keyName of keyNames) {
                if ((state.grants.get(grantKey(modelName, keyName)) ?? 0) & bit) on += 1;
            }
        }
        const total = models.length * keyNames.length;
        const value = total === 0 || on === 0 ? false : on === total ? true : 'indeterminate';
        return (
            <span className="w-7 flex justify-center">
                <Checkbox
                    checked={value}
                    disabled={total === 0}
                    onCheckedChange={() => {
                        // 已全开则整片取消, 否则整片打开; 协议位清空即该条授权不存在, 直接从 Map 移除。
                        // 写入逻辑在 grantColumns.applyGrantToggle —— 取消勾选必须真的清位,
                        // 这条要是回退(例如只改了本地展示), 界面看着取消成功, 保存后却仍生效。
                        setState({ ...state, grants: applyGrantToggle(state.grants, models, keyNames, bit, value, grantKey) });
                    }}
                />
            </span>
        );
    };

    return (
        <>
            {/* 列顺序由 grantColumns 统一给出: 表头文案与这里共用一份判据, 才不会出现
                "表头写了 video、下面没有那一格"的分叉。 */}
            {grantColumns(state).map((bit) => cell(bit))}
            <span className="w-7 flex justify-center">
                {remove && (
                    <IconButton
                        onClick={remove}
                        disabled={models.length === 0}
                        className="size-7 hover:text-destructive"
                        tip={tip}
                    >
                        <Icon className="size-3.5" />
                    </IconButton>
                )}
            </span>
        </>
    );
}

// FormGrants 模型集合与授权矩阵。
// 模型行的复选框一键设置该模型下所有凭据, 凭据子行只改自己那一条授权;
// 协议位全为空即该授权不存在, 提交时被丢弃。
export function FormGrants({ state, setState }: {
    state: ChannelFormState;
    setState: Dispatch<SetStateAction<ChannelFormState>>;
}) {
    const t = useTranslations('channel.form');
    const { probe, pendingKey } = useModelProbe();
    const verifyAnthropic = useFetchModel();

    const verifyModelKey = async (modelName: string, channelKey: ChannelFormState['keys'][number]) => {
        if (!channelKey.savedName || !state.channel_id) return;
        try {
            const result = await verifyAnthropic.mutateAsync({
                channel_id: state.channel_id,
                key_name: channelKey.savedName,
                verify_anthropic_model: modelName,
            });
            if (!result.some((model) => model.name === modelName && (model.protocols & Protocol.AnthropicMessage) !== 0)) {
                toast.error(t('verifyAnthropicFailed'));
                return;
            }
            setState((current) => {
                if (!current.models.includes(modelName) || !current.keys.some((key) =>
                    key.name === channelKey.name && key.savedName === channelKey.savedName && key.key === channelKey.key)) return current;
                const grants = new Map(current.grants);
                const id = grantKey(modelName, channelKey.name);
                grants.set(id, (grants.get(id) ?? 0) | Protocol.AnthropicMessage);
                return { ...current, grants };
            });
            toast.success(t('verifyAnthropicPassed'));
        } catch (error) {
            toast.error(t('verifyAnthropicFailed'), { description: String(error) });
        }
    };
    // 模型级自动添加条件: 与模型页共用同一份数据, 在这里就地编辑, 不必切页面。
    const { data: autoAddRules } = useModelAutoAddRules();
    const [expanded, setExpanded] = useState<Set<string>>(new Set()); // 已展开的模型名, 支持同时展开多个。
    const [adding, setAdding] = useState('');
    const [selectedKey, setSelectedKey] = useState('');

    const keyNames = state.keys.map((k) => k.name);
    const activeKey = keyNames.includes(selectedKey) ? selectedKey : (keyNames[0] ?? '');
    const allExpanded = state.models.length > 0 && state.models.every((m) => expanded.has(m));

    // removeGrant 移除该模型在指定凭据上的授权, 模型与凭据本身保留。
    const removeGrant = (modelName: string, keyName: string) => {
        const grants = new Map(state.grants);
        grants.delete(grantKey(modelName, keyName));
        setState({ ...state, grants });
    };

    const removeModel = (modelName: string) => {
        const grants = new Map(state.grants);
        for (const keyName of keyNames) grants.delete(grantKey(modelName, keyName));
        setState({ ...state, models: state.models.filter((m) => m !== modelName), grants });
    };

    // 自定义模型直接授权给当前选中的凭据, 协议位沿用该凭据在其他模型上已有的并集。
    // 并集来自此前刷新探测出的结果, 即该凭据确实讲得通的协议; 该凭据尚无任何授权时退回 Responses
    // (讯飞渠道退回 Chat|Spark: API 鉴权优先、原生 WebSocket 兜底, 纯 WebSocket 用法取消 Chat 勾选), 与探测的默认一致。
    const addModel = () => {
        const name = adding.trim();
        if (!name || state.models.includes(name)) return;
        let protocols = 0;
        for (const modelName of state.models) {
            protocols |= state.grants.get(grantKey(modelName, activeKey)) ?? 0;
        }
        const grants = new Map(state.grants);
        // 订阅渠道只能走 Gemini CLI 信封: 它的上游地址只讲 v1internal:generateContent,
        // 给 OpenAI/Anthropic 协议位会让转发拼出 /v1/chat/completions 并直接 404。
        const fallback =
            state.dialect === 'xunfei'
                ? Protocol.OpenAIChatCompletion | Protocol.XunfeiSpark
                : state.dialect === 'subscription'
                    ? Protocol.GeminiCLI
                    : Protocol.OpenAIResponse;
        if (activeKey) grants.set(grantKey(name, activeKey), protocols || fallback);
        setState({ ...state, models: [...state.models, name], grants });
        setAdding('');
    };

    if (state.keys.length === 0) {
        return <p className="flex h-full items-center justify-center text-sm text-muted-foreground">{t('keysRequiredFirst')}</p>;
    }

    return (
        // 撑满步骤区高度, 模型列表内部滚动, 避免与步骤区形成两层滚动容器。
        <div className="flex flex-col gap-3 h-full min-h-0">
            {/* 凭据选择同时作用于自定义添加与刷新, 使新增模型与它所属的凭据在同一行里对应清楚。 */}
            <div className="flex items-center gap-2 shrink-0">
                <Select value={activeKey} onValueChange={setSelectedKey}>
                    <SelectTrigger className="rounded-xl h-9 w-32"><SelectValue /></SelectTrigger>
                    <SelectContent className="rounded-xl">
                        {state.keys.map((k) => (
                            <SelectItem key={k.name} value={k.name} className="rounded-lg">{k.name}</SelectItem>
                        ))}
                    </SelectContent>
                </Select>
                <Input
                    value={adding}
                    onChange={(e) => setAdding(e.target.value)}
                    onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addModel(); } }}
                    placeholder={t('modelCustomPlaceholder')}
                    className="rounded-xl h-9 flex-1"
                />
                <IconButton
                    onClick={addModel}
                    disabled={!adding.trim() || state.models.includes(adding.trim())}
                    className="size-9"
                    tip={t('modelAdd')}
                >
                    <Plus className="size-4" />
                </IconButton>
                <IconButton
                    onClick={() => probe(state, setState, activeKey)}
                    disabled={pendingKey !== null || !modelProbeRequest(state, activeKey)}
                    className="size-9"
                    tip={t('modelRefresh')}
                >
                    <RefreshCw className={`size-4 ${pendingKey !== null ? 'animate-spin' : ''}`} />
                </IconButton>
            </div>

            <div className="flex-1 min-h-0 flex flex-col rounded-xl border border-border overflow-hidden">
                {/* 展开折叠在最左, 与下面模型行的箭头同侧; 协议标签, 三个批量勾选和清空靠右成组。
                    标签用 ml-auto 顶到右侧, 紧挨复选框, 才能读作这三列的表头。 */}
                <div className="flex items-center gap-1 px-3 py-2 border-b border-border bg-muted/30 shrink-0">
                    {/* 全部展开与全部折叠共用一个按钮: 已全展开时折叠, 否则展开全部。 */}
                    <IconButton
                        onClick={() => setExpanded(allExpanded ? new Set() : new Set(state.models))}
                        disabled={state.models.length === 0}
                        className="size-5"
                        tip={allExpanded ? t('grantCollapseAll') : t('grantExpandAll')}
                    >
                        {allExpanded ? <ChevronsDownUp className="size-3.5" /> : <ChevronsUpDown className="size-3.5" />}
                    </IconButton>
                    {/* 协议列的表头: 语言无关的协议缩写, 故只随列数增减, 不做逐词翻译。
                        表头必须给**每一列**一个名字, 且顺序与列一致 —— 少一个名字, 用户看到 N 个复选框
                        只有 N-1 个标签, 只能按位置猜, 猜错就勾到隔壁协议(视频勾成图片这类错误不会报错,
                        只会让请求打到错的端点)。
                        拼成**一个**字符串而不是相邻的多个表达式: 后者在 HTML 里会夹进 <!-- --> 注释标记,
                        把表头文本切断(读取与复制都会带上它)。 */}
                    <span className="ml-auto min-w-0 truncate text-xs text-muted-foreground">
                        {[
                            t('grantProtocols'),
                            videoColumnVisible(state) ? t('grantProtocolVideo') : '',
                            sparkColumnVisible(state) ? t('grantProtocolSpark') : '',
                            embeddingColumnVisible(state) ? t('grantProtocolEmbedding') : '',
                            audioColumnVisible(state) ? t('grantProtocolAudio') : '',
                        ].filter((part) => part !== '').join(' / ')}
                    </span>
                    {/* 表头覆盖全部模型全部凭据, 故勾选即批量, 删除即清空全部模型及其授权。 */}
                    <GrantCells
                        state={state} setState={setState}
                        models={state.models} keyNames={keyNames}
                        remove={() => setState({ ...state, models: [], grants: new Map() })}
                        icon={Eraser}
                        tip={t('grantClearAll')}
                    />
                </div>

                <div className="flex-1 min-h-0 overflow-y-auto overscroll-contain">
                    {state.models.length === 0 ? (
                        <p className="px-3 py-6 text-center text-sm text-muted-foreground">{t('modelNoSelected')}</p>
                    ) : state.models.map((modelName) => {
                        const isOpen = expanded.has(modelName);
                        const context = state.model_contexts?.[modelName];
                        const granted = keyNames.filter(
                            (keyName) => (state.grants.get(grantKey(modelName, keyName)) ?? 0) !== 0
                        ).length;
                        return (
                            <div key={modelName} className="border-b border-border last:border-0">
                                <div className="flex items-center gap-1 px-3 py-2">
                                    <button
                                        type="button"
                                        onClick={() => setExpanded((prev) => {
                                            const next = new Set(prev);
                                            if (!next.delete(modelName)) next.add(modelName);
                                            return next;
                                        })}
                                        className="flex items-center gap-1.5 flex-1 min-w-0 text-left"
                                    >
                                        <ChevronRight className={`size-3.5 shrink-0 text-muted-foreground transition-transform ${isOpen ? 'rotate-90' : ''}`} />
                                        <span className="text-sm truncate">{modelName}</span>
                                        {context && (
                                            <span className="text-xs text-muted-foreground tabular-nums shrink-0" title="models.dev">
                                                {t('modelContext', { count: context })}
                                            </span>
                                        )}
                                        <span className="text-xs text-muted-foreground tabular-nums shrink-0">
                                            {granted}/{keyNames.length}
                                        </span>
                                    </button>
                                    {/* 自动添加条件按(用户, 模型)存: 在这里给模型调条件, 影响的是该用户所有渠道探测到这个模型时的并入判定。
                                        放在模型行上而不是设置页: 「这个模型要不要收」正是在挑模型时才会想到的事。 */}
                                    <ModelRuleEditor
                                        modelName={modelName}
                                        rule={autoAddRules?.get(modelName.toLowerCase())}
                                    />
                                    <GrantCells
                                        state={state} setState={setState}
                                        models={[modelName]} keyNames={keyNames}
                                        remove={() => removeModel(modelName)}
                                        icon={Trash2}
                                        tip={t('modelRemove')}
                                    />
                                </div>

                                {/* 未授权的凭据也要列出, 否则没有入口给它打勾; 压暗以区分于已授权的凭据。 */}
                                {isOpen && state.keys.map((channelKey) => {
                                    const protocols = state.grants.get(grantKey(modelName, channelKey.name)) ?? 0;
                                    return (
                                        <div
                                            key={channelKey.name}
                                            className={`flex items-center gap-1 pl-9 pr-3 py-1.5 bg-muted/20 ${protocols === 0 ? 'opacity-45' : ''}`}
                                        >
                                            <span className="flex-1 text-xs text-muted-foreground truncate">{channelKey.name}</span>
                                            {(!state.dialect || state.dialect === 'generic') && state.channel_id && channelKey.savedName && channelKey.enabled && channelKey.key.includes('••••') && (
                                                <IconButton
                                                    onClick={() => void verifyModelKey(modelName, channelKey)}
                                                    disabled={verifyAnthropic.isPending || pendingKey !== null}
                                                    className="size-6 shrink-0"
                                                    tip={t('verifyAnthropic')}
                                                >
                                                    <FlaskConical className="size-3.5" />
                                                </IconButton>
                                            )}
                                            <GrantCells
                                                state={state} setState={setState}
                                                models={[modelName]} keyNames={[channelKey.name]}
                                                remove={protocols !== 0 ? () => removeGrant(modelName, channelKey.name) : undefined}
                                                icon={Trash2}
                                                tip={t('grantRemove')}
                                            />
                                        </div>
                                    );
                                })}
                            </div>
                        );
                    })}
                </div>
            </div>
        </div>
    );
}

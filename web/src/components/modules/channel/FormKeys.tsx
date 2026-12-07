import { useState } from 'react';
import { Plus, Trash2, Pencil, Check, RefreshCw } from 'lucide-react';
import { useTranslations } from 'use-intl';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { IconButton } from '@/components/common/IconButton';
import { modelProbeRequest, useModelProbe } from './probe';
import { grantKey, inheritChannelGrantsForNewKey, type ChannelFormState } from './state';
import { AccountImport } from './AccountImport';
import { AccountImportBatch } from './AccountImportBatch';
import { AccountIdentity, AccountStateBadge } from './AccountBadge';

// maskKey 显示凭据尾部, 其余以点替代; 过短的秘密连首尾都遮不住, 整条掩掉。
function maskKey(key: string) {
    return key.length <= 8 ? '••••••••' : `${key.slice(0, 3)}••••${key.slice(-4)}`;
}

// KeyDraft 是正在编辑的那一份凭据草稿; 讯飞三项对通用渠道恒为空, 填不填都不影响提交。
type KeyDraft = { name: string; key: string; app_id: string; api_secret: string; domain: string };

const emptyDraft: KeyDraft = { name: '', key: '', app_id: '', api_secret: '', domain: '' };

// FormKeys 渠道凭据的增删改。
// 凭据改名后其授权要跟着改名, 否则授权会指向已不存在的凭据; 删除凭据同时删掉它的全部授权。
export function FormKeys({ state, setState, channelId, onAccountImported }: {
    state: ChannelFormState;
    setState: (next: ChannelFormState) => void;
    // channelId 只在编辑已存在的渠道时有值。账号导入走独立接口(直接落库),
    // 而本组件管理的是尚未提交的表单草稿 —— 两者语义不同, 所以导入入口只在
    // 渠道已存在时给出: 新建渠道还没有凭据表可写, 此时导入必然失败。
    channelId?: number;
    // 导入成功后让父级重新拉渠道详情: 导入的凭据直接进了库, 不会出现在 state.keys 草稿里,
    // 不重拉的话使用者会以为导入没生效。
    onAccountImported?: () => void;
}) {
    const t = useTranslations('channel.form');
    const { probe, pendingKey } = useModelProbe();
    // editing 用凭据名而不是下标定位: 名字是渠道内唯一标识, 删除其他行时不会错位到别的凭据上。
    const [editing, setEditing] = useState<string | null>(null);
    const [draft, setDraft] = useState<KeyDraft>(emptyDraft);

    const renameGrants = (from: string, to: string) => {
        const grants = new Map(state.grants);
        for (const modelName of state.models) {
            const old = grantKey(modelName, from);
            const grant = grants.get(old);
            if (grant === undefined) continue;
            grants.delete(old);
            grants.set(grantKey(modelName, to), grant);
        }
        return grants;
    };

    const commit = (current: string) => {
        const name = draft.name.trim();
        if (!name || state.keys.some((k) => k.name === name && k.name !== current)) return;
        setState({
            ...state,
            // 两个秘密留空表示不改: 输入框是掩码态, 用户常只改名称或只换其中一个秘密, 空着提交会把旧值冲掉。
            keys: state.keys.map((k) => (k.name === current ? {
                ...k,
                name,
                key: draft.key.trim() || k.key,
                app_id: draft.app_id.trim() || k.app_id,
                api_secret: draft.api_secret.trim() || k.api_secret,
                domain: draft.domain.trim(),
            } : k)),
            grants: name === current ? state.grants : renameGrants(current, name),
        });
        setEditing(null);
    };

    const remove = (name: string) => {
        const grants = new Map(state.grants);
        for (const modelName of state.models) grants.delete(grantKey(modelName, name));
        setState({ ...state, keys: state.keys.filter((k) => k.name !== name), grants });
        // 删掉的正好是正在编辑的那一行时退出编辑态, 否则保留原编辑目标。
        setEditing((current) => (current === name ? null : current));
    };

    const grantCount = (keyName: string) =>
        state.models.filter((m) => (state.grants.get(grantKey(m, keyName)) ?? 0) !== 0).length;

    const add = () => {
        // 名称在渠道内唯一, 递增取一个未占用的默认名；自动继承当前渠道已有模型授权，直接加入轮询池。
        let n = state.keys.length + 1;
        while (state.keys.some((k) => k.name === `key-${n}`)) n += 1;
        const newName = `key-${n}`;
        const grants = inheritChannelGrantsForNewKey(state.models, state.keys, state.grants, newName);
        setState({ ...state, keys: [...state.keys, { ...emptyDraft, name: newName, enabled: true }], grants });
        setDraft({ ...emptyDraft, name: newName });
        setEditing(newName);
    };

    return (
        // 撑满步骤区高度, 凭据列表内部滚动。
        <div className="flex flex-col gap-3 h-full min-h-0">
            <div className="flex items-center justify-between shrink-0">
                <span className="text-sm font-medium">{t('keys')} ({state.keys.length})</span>
                <div className="flex items-center gap-1">
                    {/* 导入账号只在编辑已存在的渠道时出现: 新建渠道还没有可写的凭据表。 */}
                    {channelId !== undefined && (
                        <div className="flex items-center gap-1">
                            {/* 方言一并传下去: 导入弹层据此在选平台时就拦住"这个渠道不收这个平台"的错误,
                                而不是让它在转发期以 403 + 30 分钟熔断的形式发作。 */}
                            <AccountImport channelId={channelId} dialect={state.dialect} onImported={onAccountImported} />
                            <AccountImportBatch channelId={channelId} dialect={state.dialect} onImported={onAccountImported} />
                        </div>
                    )}
                    <IconButton onClick={add} className="size-9" tip={t('keyAdd')}>
                        <Plus className="size-4" />
                    </IconButton>
                </div>
            </div>

            <div className="flex-1 min-h-0 overflow-y-auto overscroll-contain space-y-2">
                {state.keys.map((channelKey) => editing === channelKey.name ? (
                    <div key={channelKey.name} className="rounded-xl border border-border p-2 space-y-2">
                        <div className="flex items-center gap-2">
                            <Input
                                value={draft.name}
                                onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                                placeholder={t('keyName')}
                                className="rounded-lg h-9 w-32"
                            />
                            {/* 秘密一律走掩码输入: 明文出现在屏幕上就会被肩窥或截屏带走。 */}
                            <Input
                                type="password"
                                autoComplete="off"
                                value={draft.key}
                                onChange={(e) => setDraft({ ...draft, key: e.target.value })}
                                placeholder={channelKey.key ? t('keySecretKeep') : state.dialect === 'xunfei' ? t('keyXunfei') : t('apiKey')}
                                className="rounded-lg h-9 flex-1"
                            />
                            <IconButton
                                onClick={() => commit(channelKey.name)}
                                disabled={!draft.name.trim()}
                                className="size-9"
                                tip={t('save')}
                            >
                                <Check className="size-4" />
                            </IconButton>
                        </div>
                        {/* 讯飞星火的凭据另要三项, 摆在第二行; 其他渠道不显示, 免得让人以为每个渠道都得填。 */}
                        {state.dialect === 'xunfei' && (
                            <div className="flex items-center gap-2">
                                <Input
                                    value={draft.app_id}
                                    onChange={(e) => setDraft({ ...draft, app_id: e.target.value })}
                                    placeholder={t('keyAppId')}
                                    className="rounded-lg h-9 w-32"
                                />
                                <Input
                                    type="password"
                                    autoComplete="off"
                                    value={draft.api_secret}
                                    onChange={(e) => setDraft({ ...draft, api_secret: e.target.value })}
                                    placeholder={channelKey.api_secret ? t('keySecretKeep') : t('keyApiSecret')}
                                    className="rounded-lg h-9 flex-1"
                                />
                                <Input
                                    value={draft.domain}
                                    onChange={(e) => setDraft({ ...draft, domain: e.target.value })}
                                    placeholder={t('keyDomain')}
                                    className="rounded-lg h-9 w-32"
                                />
                                {/* 与保存按钮同宽, 让两行的输入框左右对齐。 */}
                                <span className="size-9 shrink-0" />
                            </div>
                        )}
                    </div>
                ) : (
                    <div key={channelKey.name} className="flex items-center gap-3 rounded-xl border border-border px-3 py-2">
                        <span className="text-sm font-medium truncate w-32">{channelKey.name}</span>
                        {/* 讯飞凭据多两个可读标识, 秘密则一律只露掩码。 */}
                        {state.dialect === 'xunfei' && (
                            <>
                                <span className="text-xs font-mono text-muted-foreground truncate w-20">
                                    {channelKey.app_id || t('keyEmpty')}
                                </span>
                                <span className="text-xs font-mono text-muted-foreground truncate w-24">
                                    {channelKey.domain || t('keyEmpty')}
                                </span>
                            </>
                        )}
                        {channelKey.account_kind ? (
                            <>
                                <span className="flex-1 min-w-0"><AccountIdentity channelKey={channelKey} /></span>
                                <AccountStateBadge channelKey={channelKey} />
                            </>
                        ) : (
                            <span className="text-xs font-mono text-muted-foreground flex-1 truncate">
                                {channelKey.key ? maskKey(channelKey.key) : t('keyEmpty')}
                                {state.dialect === 'xunfei' && ` / ${channelKey.api_secret ? maskKey(channelKey.api_secret) : t('keyEmpty')}`}
                            </span>
                        )}
                        {/* 只显示该凭据自己的授权数, 模型集合是渠道级共享的, 总数对每条凭据都一样, 摆出来会被误读成它已获取的模型数。 */}
                        <span className="text-xs text-muted-foreground tabular-nums">
                            {grantCount(channelKey.name)}
                        </span>
                        <Switch
                            checked={channelKey.enabled}
                            onCheckedChange={(checked) => setState({
                                ...state,
                                keys: state.keys.map((k) => (k.name === channelKey.name ? { ...k, enabled: checked } : k)),
                            })}
                        />
                        {/* 逐条凭据探测: 各凭据在上游被授权的模型不同, 需按凭据分别取回。 */}
                        <IconButton
                            onClick={() => probe(state, setState, channelKey.name)}
                            disabled={pendingKey !== null || !modelProbeRequest(state, channelKey.name)}
                            className="size-8"
                            tip={t('modelRefresh')}
                        >
                            <RefreshCw className={`size-4 ${pendingKey === channelKey.name ? 'animate-spin' : ''}`} />
                        </IconButton>
                        <IconButton
                            onClick={() => {
                                // 秘密不回填输入框: 编辑态只显示掩码, 留空提交即保持原值。
                                setDraft({
                                    name: channelKey.name,
                                    key: '',
                                    app_id: channelKey.app_id,
                                    api_secret: '',
                                    domain: channelKey.domain,
                                });
                                setEditing(channelKey.name);
                            }}
                            className="size-8"
                            tip={t('edit')}
                        >
                            <Pencil className="size-4" />
                        </IconButton>
                        <IconButton
                            onClick={() => remove(channelKey.name)}
                            className="size-8 hover:text-destructive"
                            tip={t('delete')}
                        >
                            <Trash2 className="size-4" />
                        </IconButton>
                    </div>
                ))}
            </div>
        </div>
    );
}

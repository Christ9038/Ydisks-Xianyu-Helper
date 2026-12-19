import { useCallback, useEffect, useRef, useState } from 'react';
import { agentReplyErrorMessage, agentReplyPayloadFromForm, validateAgentReplyForm } from './agentReply';
import type { AgentReplyForm } from './agentReply';
import { deleteItemGroup, getItemGroups, updateItemGroup } from './api';
import type { AgentReplyProtocol, ItemGroup, ItemGroupPayload } from './api';
import { isCurrentRequest, nextRequestGeneration } from './interactionState';

// ITEM_GROUP_NAME_MAX_LENGTH 是分组名称允许的最大字符数，与后端校验一致。
export const ITEM_GROUP_NAME_MAX_LENGTH = 64;
// ItemGroupDraft 是分组 Agent 配置编辑草稿；分组与成员在商品页管理，这里只编辑已有分组的调用配置。
// form.tokenValue 是敏感值，只存在于内存。
export interface ItemGroupDraft {
  // id 是正在配置 Agent 的已有分组标识。
  id: string;
  // name 是分组名称草稿。
  name: string;
  // form 是该组 Agent 配置草稿，字段与账号全局 Agent 配置一致。
  form: AgentReplyForm;
  // tokenConfigured 表示服务端已为该组保存令牌，令牌明文不会回到浏览器。
  tokenConfigured: boolean;
}

// ItemGroupToast 是一次分组操作的短提示，文案不包含任何凭证。
export interface ItemGroupToast {
  // type 决定提示的语义颜色。
  type: 'success' | 'error';
  // text 是提示文案。
  text: string;
}

// itemGroupDraftFromGroup 由服务端分组生成编辑草稿；令牌命令回到 retain，不携带任何令牌明文。
export const itemGroupDraftFromGroup = (group: ItemGroup): ItemGroupDraft => ({
  id: group.id,
  name: group.name,
  form: {
    enabled: group.enabled,
    endpointUrl: group.endpoint_url,
    requestTimeoutSeconds: group.request_timeout_seconds,
    maxSessionSeconds: group.max_session_seconds,
    orderContextEnabled: group.order_context_enabled,
    protocol: group.protocol,
    model: group.model,
    systemPrompt: group.system_prompt,
    tokenAction: 'retain',
    tokenValue: '',
  },
  tokenConfigured: group.token_configured,
});

// itemGroupPayloadFromDraft 把编辑草稿转换为写入载荷，名称和地址首尾空白会被裁剪。
export const itemGroupPayloadFromDraft = (draft: ItemGroupDraft): ItemGroupPayload => {
  // agentPayload 是与全局 Agent 配置共用的字段映射结果。
  const agentPayload = agentReplyPayloadFromForm(draft.form);
  return {
    name: draft.name.trim(),
    enabled: agentPayload.enabled,
    endpoint_url: agentPayload.endpoint_url,
    request_timeout_seconds: agentPayload.request_timeout_seconds,
    max_session_seconds: agentPayload.max_session_seconds,
    order_context_enabled: agentPayload.order_context_enabled,
    protocol: agentPayload.protocol,
    model: agentPayload.model,
    system_prompt: agentPayload.system_prompt,
    token_action: agentPayload.token_action,
    token_value: agentPayload.token_value,
    // 成员由商品页管理，Agent 配置载荷不携带成员，保存配置不会清掉组内商品。
    item_ids: [],
  };
};

// validateItemGroupDraft 在提交前校验分组草稿并返回第一条问题；空串表示通过。
// Agent 字段校验与全局配置共用同一套规则（启用时地址必填、超时区间、令牌替换需输入新值等）。
export const validateItemGroupDraft = (draft: ItemGroupDraft): string => {
  if (!draft.name.trim()) return '请填写分组名称';
  // nameLength 按码点计数名称长度，与后端按 rune 计数的上限口径一致。
  const nameLength = [...draft.name.trim()].length;
  if (nameLength > ITEM_GROUP_NAME_MAX_LENGTH) return `分组名称不能超过 ${ITEM_GROUP_NAME_MAX_LENGTH} 个字符`;
  return validateAgentReplyForm(draft.form, false);
};

// itemGroupProtocolLabel 返回协议在分组列表中的展示名称。
export const itemGroupProtocolLabel = (protocol: AgentReplyProtocol): string => (
  { dify: 'Dify', fastgpt: 'FastGPT', v1: '自建 Agent（v1）', openai: 'OpenAI 兼容', anthropic: 'Anthropic' }[protocol]
);

// useItemGroups 管理账号商品分组的列表、Agent 配置草稿和写操作；分组与成员在商品页管理，
// 这里只配置每个分组调用的 Agent，保存配置不触碰成员。accountID 为空表示尚未选择账号，
// 此时不发请求；读取带最新代次和取消信号，账号切换或卸载后到达的响应不会覆盖当前状态，
// 编辑草稿（含令牌明文）随账号切换丢弃。
export const useItemGroups = (accountID: string) => {
  // groups 是服务端最近一次确认的分组列表，含每组商品数所需的成员标识。
  const [groups, setGroups] = useState<ItemGroup[]>([]);
  // loading 表示分组读取是否在途，setLoading 只由最新一代读取收口。
  const [loading, setLoading] = useState(false);
  // loadError 保存最近一次分组读取失败文案，setLoadError 在读取成功后清空它。
  const [loadError, setLoadError] = useState('');
  // draft 是正在配置 Agent 的分组草稿；null 表示编辑器关闭。
  const [draft, setDraft] = useState<ItemGroupDraft | null>(null);
  // submitting 表示保存或删除请求在途，期间禁用写操作按钮。
  const [submitting, setSubmitting] = useState(false);
  // toast 是最近一次操作反馈。
  const [toast, setToast] = useState<ItemGroupToast | null>(null);
  // loadGeneration 保存读取请求的最新代次，用于丢弃过期响应。
  const loadGeneration = useRef(0);
  // loadAbort 取消被新请求取代的在途读取。
  const loadAbort = useRef<AbortController | null>(null);
  // accountRef 保存最新账号，供异步回调判断响应是否仍属于当前账号。
  const accountRef = useRef(accountID);
  accountRef.current = accountID;
  // busyRef 同步记录是否有写操作在途，用于即时拒绝重复提交，不依赖异步的 React 状态。
  const busyRef = useRef(false);

  // reload 读取当前账号的分组列表；过期响应不覆盖当前状态。
  const reload = useCallback(/* 当前回调按最新代次加载分组列表。 */ async () => {
    // generation 标识本次读取的代次。
    const generation = nextRequestGeneration(loadGeneration.current);
    loadGeneration.current = generation;
    // key 是发起读取时的账号，响应返回时用于核对是否仍然有效。
    const key = accountRef.current;
    loadAbort.current?.abort();
    if (!key) {
      setGroups([]);
      setLoadError('');
      setLoading(false);
      return;
    }
    // controller 用于在新请求或卸载时取消本次读取。
    const controller = new AbortController();
    loadAbort.current = controller;
    setLoading(true);
    try {
      // loadedGroups 是服务端确认的当前账号分组列表。
      const loadedGroups = await getItemGroups(key, { signal: controller.signal });
      if (!isCurrentRequest(generation, loadGeneration.current, key, accountRef.current)) return;
      setGroups(loadedGroups);
      setLoadError('');
    } catch (/* failure 是分组读取失败原因。 */ failure) {
      if (!isCurrentRequest(generation, loadGeneration.current, key, accountRef.current)) return;
      setLoadError(agentReplyErrorMessage(failure));
    } finally {
      if (generation === loadGeneration.current) setLoading(false);
    }
  }, []);

  useEffect(/* 当前副作用在账号变化时丢弃旧账号草稿与列表并重新加载，卸载时取消在途读取。 */ () => {
    setDraft(null);
    setGroups([]);
    void reload();
    return /* 当前回调使卸载或切换账号后到达的响应失效并取消请求。 */ () => {
      loadGeneration.current = nextRequestGeneration(loadGeneration.current);
      loadAbort.current?.abort();
    };
  }, [accountID, reload]);

  // openEdit 打开已有分组的 Agent 配置编辑器，草稿与服务端列表互不共享引用。
  const openEdit = useCallback(/* 当前回调由分组生成独立草稿并打开编辑器。 */ (group: ItemGroup) => setDraft(itemGroupDraftFromGroup(group)), []);

  // closeEditor 关闭编辑器，草稿中的令牌明文随之丢弃。
  const closeEditor = useCallback(/* 当前回调清空编辑草稿。 */ () => setDraft(null), []);

  // updateDraft 合并草稿顶层字段（名称等）。
  const updateDraft = useCallback(/* 当前回调以函数式更新合并草稿字段。 */ (patch: Partial<ItemGroupDraft>) => {
    setDraft(/* current 是更新前的编辑草稿，编辑器关闭时保持关闭。 */ current => (current ? { ...current, ...patch } : current));
  }, []);

  // updateForm 合并草稿内的 Agent 配置字段。
  const updateForm = useCallback(/* 当前回调以函数式更新合并 Agent 配置字段。 */ (patch: Partial<AgentReplyForm>) => {
    setDraft(/* current 是更新前的编辑草稿，编辑器关闭时保持关闭。 */ current => (current ? { ...current, form: { ...current.form, ...patch } } : current));
  }, []);

  // setTokenValue 处理令牌输入：已配置令牌时输入视为替换；未配置时清空输入回到保留（即无令牌）。
  const setTokenValue = useCallback(/* 当前回调根据输入内容决定令牌写入命令。 */ (value: string) => {
    setDraft(/* current 是更新前的编辑草稿，编辑器关闭时保持关闭。 */ current => (current ? {
      ...current,
      form: {
        ...current.form,
        tokenAction: value === '' && !current.tokenConfigured ? 'retain' : 'replace',
        tokenValue: value,
      },
    } : current));
  }, []);

  // beginReplaceToken 进入“更换令牌”输入状态。
  const beginReplaceToken = useCallback(/* 当前回调切换到替换命令并清空输入。 */ () => updateForm({ tokenAction: 'replace', tokenValue: '' }), [updateForm]);
  // markClearToken 标记保存时清除已保存令牌。
  const markClearToken = useCallback(/* 当前回调切换到清除命令并丢弃输入。 */ () => updateForm({ tokenAction: 'clear', tokenValue: '' }), [updateForm]);
  // keepToken 撤销更换或清除，保留已保存令牌。
  const keepToken = useCallback(/* 当前回调回到保留命令并丢弃输入。 */ () => updateForm({ tokenAction: 'retain', tokenValue: '' }), [updateForm]);

  // save 校验并保存分组的 Agent 配置；成员由商品页管理，这里不调用成员接口，保存不会清成员。
  const save = useCallback(/* 当前回调校验草稿后保存分组 Agent 配置。 */ async (): Promise<boolean> => {
    if (!accountID || !draft || busyRef.current) return false;
    if (!draft.id) {
      setToast({ type: 'error', text: '请先在商品页新建分组，再回来配置 Agent' });
      return false;
    }
    // problem 是草稿校验发现的第一个问题。
    const problem = validateItemGroupDraft(draft);
    if (problem) {
      setToast({ type: 'error', text: problem });
      return false;
    }
    // key 是发起保存时的账号，响应返回时用于核对是否仍然有效。
    const key = accountID;
    // payload 是本次保存提交的分组 Agent 配置，不携带成员。
    const payload = itemGroupPayloadFromDraft(draft);
    busyRef.current = true;
    setSubmitting(true);
    try {
      await updateItemGroup(key, draft.id, payload);
      if (accountRef.current === key) {
        setDraft(null);
        setToast({ type: 'success', text: '保存成功' });
        void reload();
      }
      return true;
    } catch (/* error 是 Agent 配置保存失败的原因，编辑器保留以便修正重试。 */ error) {
      if (accountRef.current === key) {
        setToast({ type: 'error', text: agentReplyErrorMessage(error) });
        void reload();
      }
      return false;
    } finally {
      busyRef.current = false;
      setSubmitting(false);
    }
  }, [accountID, draft, reload]);

  // remove 删除一个分组；组内商品删除后回到未分组状态，走账号全局 Agent，该组 Agent 配置一并删除。
  const remove = useCallback(/* 当前回调删除分组并刷新列表。 */ async (group: ItemGroup): Promise<boolean> => {
    if (!accountID || busyRef.current) return false;
    // key 是发起删除时的账号，响应返回时用于核对是否仍然有效。
    const key = accountID;
    busyRef.current = true;
    setSubmitting(true);
    try {
      await deleteItemGroup(key, group.id);
      if (accountRef.current === key) {
        setDraft(/* current 是当前编辑草稿，正在编辑被删分组时一并关闭编辑器。 */ current => (current?.id === group.id ? null : current));
        setToast({ type: 'success', text: '删除成功' });
        void reload();
      }
      return true;
    } catch (/* error 是删除分组失败的原因。 */ error) {
      if (accountRef.current === key) setToast({ type: 'error', text: agentReplyErrorMessage(error) });
      return false;
    } finally {
      busyRef.current = false;
      setSubmitting(false);
    }
  }, [accountID, reload]);

  // dismissToast 清除提示。
  const dismissToast = useCallback(/* 当前回调清除提示。 */ () => setToast(null), []);

  return {
    groups, loading, loadError, draft, submitting, toast,
    reload, openEdit, closeEditor, updateDraft, updateForm,
    setTokenValue, beginReplaceToken, markClearToken, keepToken,
    save, remove, dismissToast,
  };
};

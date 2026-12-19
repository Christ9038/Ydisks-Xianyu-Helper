import { useCallback, useEffect, useRef, useState } from 'react';
import { agentReplyErrorMessage, agentReplyPayloadFromForm, emptyAgentReplyForm, validateAgentReplyForm } from './agentReply';
import type { AgentReplyForm } from './agentReply';
import { createItemGroup, deleteItemGroup, getItemGroups, getItems, updateItemGroup, updateItemGroupItems } from './api';
import type { AgentReplyProtocol, Item, ItemGroup, ItemGroupPayload } from './api';
import { isCurrentRequest, nextRequestGeneration } from './interactionState';

// ITEM_GROUP_NAME_MAX_LENGTH 是分组名称允许的最大字符数，与后端校验一致。
export const ITEM_GROUP_NAME_MAX_LENGTH = 64;
// ITEM_GROUP_ITEMS_MAX 是单个分组可包含的商品数量上限，与后端校验一致。
export const ITEM_GROUP_ITEMS_MAX = 1000;

// ItemGroupDraft 是商品分组编辑器草稿；id 为空串表示新建，form.tokenValue 是敏感值，只存在于内存。
export interface ItemGroupDraft {
  // id 是正在编辑的分组标识；空串表示尚未创建的新分组。
  id: string;
  // name 是分组名称草稿。
  name: string;
  // form 是该组 Agent 配置草稿，字段与账号全局 Agent 配置一致。
  form: AgentReplyForm;
  // tokenConfigured 表示服务端已为该组保存令牌；新建分组为 false，令牌明文不会回到浏览器。
  tokenConfigured: boolean;
  // itemIDs 是草稿选中的组内商品平台标识集合。
  itemIDs: string[];
}

// ItemGroupMoveWarning 描述保存草稿时会从其他分组移走的一件商品。
export interface ItemGroupMoveWarning {
  // itemID 是将被移动的商品平台标识。
  itemID: string;
  // fromGroupName 是该商品当前所属分组的名称，保存后它将离开该组。
  fromGroupName: string;
}

// ItemGroupToast 是一次分组操作的短提示，文案不包含任何凭证。
export interface ItemGroupToast {
  // type 决定提示的语义颜色。
  type: 'success' | 'error';
  // text 是提示文案。
  text: string;
}

// emptyItemGroupDraft 创建空白分组草稿；默认启用，用户保存前需填写该组 Agent 地址。
export const emptyItemGroupDraft = (): ItemGroupDraft => ({
  id: '',
  name: '',
  form: { ...emptyAgentReplyForm(), enabled: true },
  tokenConfigured: false,
  itemIDs: [],
});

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
  itemIDs: [...group.item_ids],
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
    item_ids: [...draft.itemIDs],
  };
};

// validateItemGroupDraft 在提交前校验分组草稿并返回第一条问题；空串表示通过。
// Agent 字段校验与全局配置共用同一套规则（启用时地址必填、超时区间、令牌替换需输入新值等）。
export const validateItemGroupDraft = (draft: ItemGroupDraft): string => {
  if (!draft.name.trim()) return '请填写分组名称';
  // nameLength 按码点计数名称长度，与后端按 rune 计数的上限口径一致。
  const nameLength = [...draft.name.trim()].length;
  if (nameLength > ITEM_GROUP_NAME_MAX_LENGTH) return `分组名称不能超过 ${ITEM_GROUP_NAME_MAX_LENGTH} 个字符`;
  if (draft.itemIDs.length > ITEM_GROUP_ITEMS_MAX) return `单个分组最多包含 ${ITEM_GROUP_ITEMS_MAX} 件商品`;
  return validateAgentReplyForm(draft.form, false);
};

// itemGroupMoveWarnings 计算保存草稿时会被从其他分组移走的商品，用于保存前提示用户。
// groups 是服务端当前分组列表，draft 是正在编辑的草稿；草稿自身原有商品不算移动。
export const itemGroupMoveWarnings = (groups: ItemGroup[], draft: ItemGroupDraft): ItemGroupMoveWarning[] => {
  // warnings 保存将被移动的商品及其原分组名称。
  const warnings: ItemGroupMoveWarning[] = [];
  for (const /* group 是服务端当前的一个分组。 */ group of groups) {
    if (group.id === draft.id) continue;
    for (const /* itemID 是该分组内的一件商品标识。 */ itemID of group.item_ids) {
      if (draft.itemIDs.includes(itemID) && !warnings.some(/* warning 是已记录的一条移动提示。 */ warning => warning.itemID === itemID)) {
        warnings.push({ itemID, fromGroupName: group.name || '未命名分组' });
      }
    }
  }
  return warnings;
};

// itemGroupProtocolLabel 返回协议在分组列表中的展示名称。
export const itemGroupProtocolLabel = (protocol: AgentReplyProtocol): string => (
  { dify: 'Dify', fastgpt: 'FastGPT', v1: '自建 Agent（v1）', openai: 'OpenAI 兼容', anthropic: 'Anthropic' }[protocol]
);

// normalizeItemGroupItems 把商品列表接口结果归一为编辑器候选：只保留当前账号、标识非空且不重复的商品。
// accountID 是当前账号，用于剔除接口偶然返回的其他账号商品；商品缺少 cookie_id 时按当前账号处理。
export const normalizeItemGroupItems = (items: Item[], accountID: string): Item[] => {
  // result 保存归一后的商品候选，顺序与接口一致。
  const result: Item[] = [];
  // seenIDs 记录已收录的商品标识，用于去重。
  const seenIDs = new Set<string>();
  for (const /* item 是商品列表接口返回的一件商品。 */ item of items) {
    // rawItemID 是运行时可能为数值的主键候选，统一转成字符串再判定。
    const rawItemID: unknown = item?.item_id;
    // itemID 是去除首尾空白后的商品平台标识。
    const itemID = typeof rawItemID === 'string' || typeof rawItemID === 'number' ? String(rawItemID).trim() : '';
    if (!itemID || seenIDs.has(itemID)) continue;
    if (item.cookie_id && item.cookie_id !== accountID) continue;
    seenIDs.add(itemID);
    result.push({ ...item, item_id: itemID, item_title: typeof item.item_title === 'string' ? item.item_title : '' });
  }
  return result;
};

// useItemGroups 管理账号商品分组的列表、编辑草稿和写操作。
// accountID 为空表示尚未选择账号，此时不发请求；列表与商品请求带最新代次和取消信号，
// 账号切换或卸载后到达的响应不会覆盖当前状态，编辑草稿（含令牌明文）随账号切换丢弃。
export const useItemGroups = (accountID: string) => {
  // groups 是服务端最近一次确认的分组列表。
  const [groups, setGroups] = useState<ItemGroup[]>([]);
  // items 是当前账号已同步到本地的商品候选，供编辑器勾选。
  const [items, setItems] = useState<Item[]>([]);
  // loading 表示分组与商品读取是否在途，setLoading 只由最新一代读取收口。
  const [loading, setLoading] = useState(false);
  // loadError 保存最近一次分组读取失败文案，setLoadError 在读取成功后清空它。
  const [loadError, setLoadError] = useState('');
  // itemsError 保存最近一次商品候选读取失败文案，setItemsError 在读取成功后清空它。
  const [itemsError, setItemsError] = useState('');
  // draft 是正在编辑的分组草稿；null 表示编辑器关闭。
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

  // reload 并行读取当前账号的分组列表与商品候选；两者互不阻塞，商品读取失败不影响分组展示。
  const reload = useCallback(/* 当前回调按最新代次加载分组与商品。 */ async () => {
    // generation、key 标识本次读取及其账号。
    const generation = nextRequestGeneration(loadGeneration.current);
    loadGeneration.current = generation;
    // key 是发起读取时的账号，响应返回时用于核对是否仍然有效。
    const key = accountRef.current;
    loadAbort.current?.abort();
    if (!key) {
      setGroups([]);
      setItems([]);
      setLoadError('');
      setItemsError('');
      setLoading(false);
      return;
    }
    // controller 用于在新请求或卸载时取消本次读取。
    const controller = new AbortController();
    loadAbort.current = controller;
    setLoading(true);
    // groupsResult、itemsResult 是两个并行读取各自的成败结果，互不影响对方展示。
    const [groupsResult, itemsResult] = await Promise.allSettled([
      getItemGroups(key, { signal: controller.signal }),
      getItems(key, { signal: controller.signal }),
    ]);
    if (!isCurrentRequest(generation, loadGeneration.current, key, accountRef.current)) return;
    if (groupsResult.status === 'fulfilled') {
      setGroups(groupsResult.value);
      setLoadError('');
    } else {
      setLoadError(agentReplyErrorMessage(groupsResult.reason));
    }
    if (itemsResult.status === 'fulfilled') {
      setItems(normalizeItemGroupItems(Array.isArray(itemsResult.value) ? itemsResult.value : [], key));
      setItemsError('');
    } else {
      setItemsError('加载商品列表失败，编辑分组时可能看不到全部商品');
    }
    if (generation === loadGeneration.current) setLoading(false);
  }, []);

  useEffect(/* 当前副作用在账号变化时丢弃旧账号草稿与列表并重新加载，卸载时取消在途读取。 */ () => {
    setDraft(null);
    setGroups([]);
    setItems([]);
    void reload();
    return /* 当前回调使卸载或切换账号后到达的响应失效并取消请求。 */ () => {
      loadGeneration.current = nextRequestGeneration(loadGeneration.current);
      loadAbort.current?.abort();
    };
  }, [accountID, reload]);

  // openCreate 打开新建分组编辑器。
  const openCreate = useCallback(/* 当前回调打开空白分组草稿。 */ () => setDraft(emptyItemGroupDraft()), []);

  // openEdit 打开已有分组的编辑器，草稿与服务端列表互不共享引用。
  const openEdit = useCallback(/* 当前回调由分组生成独立草稿并打开编辑器。 */ (group: ItemGroup) => setDraft(itemGroupDraftFromGroup(group)), []);

  // closeEditor 关闭编辑器，草稿中的令牌明文随之丢弃。
  const closeEditor = useCallback(/* 当前回调清空编辑草稿。 */ () => setDraft(null), []);

  // updateDraft 合并草稿顶层字段（名称、商品集合等）。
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

  // toggleItem 勾选或取消勾选一件商品；已被其他分组占用的商品保存时会被移动到本组。
  const toggleItem = useCallback(/* 当前回调增删草稿选中的商品标识。 */ (itemID: string, checked: boolean) => {
    setDraft(/* current 是更新前的编辑草稿，编辑器关闭时保持关闭。 */ current => {
      if (!current) return current;
      // itemIDs 是增删后的商品集合，勾选时去重追加，取消时剔除该标识。
      const itemIDs = checked
        ? (current.itemIDs.includes(itemID) ? current.itemIDs : [...current.itemIDs, itemID])
        : current.itemIDs.filter(/* candidate 是草稿中已选的商品标识。 */ candidate => candidate !== itemID);
      return { ...current, itemIDs };
    });
  }, []);

  // save 校验并保存草稿：先保存分组配置，再保存商品集合，两步都成功才关闭编辑器。
  // 配置已保存但商品集合失败时保留编辑器并把草稿切换到已创建的分组，再次保存不会重复新建。
  const save = useCallback(/* 当前回调校验草稿后依次保存配置与商品集合。 */ async (): Promise<boolean> => {
    if (!accountID || !draft || busyRef.current) return false;
    // problem 是草稿校验发现的第一个问题。
    const problem = validateItemGroupDraft(draft);
    if (problem) {
      setToast({ type: 'error', text: problem });
      return false;
    }
    // key 是发起保存时的账号，响应返回时用于核对是否仍然有效。
    const key = accountID;
    // payload 是本次保存提交的分组配置与商品集合。
    const payload = itemGroupPayloadFromDraft(draft);
    busyRef.current = true;
    setSubmitting(true);
    // configSaved 表示分组配置是否已落库，用于区分失败发生在配置还是商品集合阶段。
    let configSaved = false;
    try {
      // savedGroup 是服务端确认的分组；更新时其标识与草稿一致，新建时携带新标识。
      const savedGroup = draft.id
        ? await updateItemGroup(key, draft.id, payload)
        : await createItemGroup(key, payload);
      configSaved = true;
      // groupID 是保存商品集合要用的分组标识，优先取服务端返回值，更新时回退草稿标识。
      const groupID = savedGroup.id || draft.id;
      if (!groupID) {
        // 新建响应未携带标识时无法继续保存商品集合；关闭编辑器避免重复新建，提示刷新后补选。
        if (accountRef.current === key) {
          setDraft(null);
          setToast({ type: 'error', text: '分组已创建，但服务端未返回分组标识，商品集合未保存，请刷新列表后编辑该分组补选商品' });
          void reload();
        }
        return false;
      }
      if (accountRef.current === key) {
        // 配置已落库：草稿切换到该分组并丢弃令牌明文，商品集合失败后再次保存只会更新同一分组。
        setDraft(/* current 是更新前的编辑草稿，编辑器关闭时保持关闭。 */ current => (current ? {
          ...current,
          id: groupID,
          // 令牌配置状态按本次写入命令推导，不依赖响应是否回带 token_configured。
          tokenConfigured: payload.token_action === 'replace' ? true : payload.token_action === 'clear' ? false : current.tokenConfigured,
          form: { ...current.form, tokenAction: 'retain', tokenValue: '' },
        } : current));
      }
      await updateItemGroupItems(key, groupID, payload.item_ids);
      if (accountRef.current === key) {
        setDraft(null);
        setToast({ type: 'success', text: '保存成功' });
        void reload();
      }
      return true;
    } catch (/* error 是配置或商品集合保存失败的原因。 */ error) {
      if (accountRef.current === key) {
        setToast({
          type: 'error',
          text: configSaved
            ? `分组配置已保存，但商品集合保存失败：${agentReplyErrorMessage(error)}`
            : agentReplyErrorMessage(error),
        });
        void reload();
      }
      return false;
    } finally {
      busyRef.current = false;
      setSubmitting(false);
    }
  }, [accountID, draft, reload]);

  // remove 删除一个分组；组内商品删除后回到未分组状态，走账号全局 Agent。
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
    groups, items, loading, loadError, itemsError, draft, submitting, toast,
    reload, openCreate, openEdit, closeEditor, updateDraft, updateForm,
    setTokenValue, beginReplaceToken, markClearToken, keepToken, toggleItem,
    save, remove, dismissToast,
  };
};

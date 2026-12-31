import {
AccountDetail,
AgentReplyPayload,
AgentReplyProtocol,
AgentReplySettings,
AgentReplyTestResult,
AgentReplyTestStatus,
AutomationAction,
AutomationIssuesEnvelope,
AutomationRulePageResponse,
AutomationRuleResponse,
AutomationTriggerType,
Card,
DefaultReply,
DefaultReplyResponse,
Item,
ItemGreetingRule,
ItemGroup,
ItemGroupMember,
ItemGroupPayload,
ItemSkuSpecs,
DeliveryTemplate,
DeliveryTemplateBinding,
KeywordTypedResponse,
MutationIDResponse,OperationResponse,
PaginatedResponse,
ReplyRule,
ReplyMatchType,
ShippingRule
} from './models';
import { SkuReadBlockedError } from './models';
import { ApiError,type RequestControlOptions } from '../../../shared/http/client';
import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import type { AutomationAuditEventListTransport,AutomationAuditEventTransport } from '../../../shared/api-contract/automation';
import { collectionFrom,objectFrom } from '../../../shared/http/contract';
export type * from './models';
import type { AuditDeliveredCard,AutomationAuditEvent,AutomationAuditPage,AutomationAuditQuery } from './auditModels';

/** 发货模板创建和更新请求体。 */
interface DeliveryTemplateWritePayload {
  /** 模板名称。 */
  name: string;
  /** 模板是否启用。 */
  enabled: boolean;
  /** 模板消息正文列表。 */
  messages: Array<{ /** 消息正文。 */ content: string }>;
}

/** 自动化规则筛选器读取非敏感账号摘要。 */
export const getAccountDetails = async (options?: RequestControlOptions): Promise<AccountDetail[]> => runContractRequest(/* signal 控制规则页账号摘要读取的取消和超时。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);

/** 自动化动作编辑器读取可选卡券组。 */
export const getCards = async (options?: RequestControlOptions): Promise<Card[]> => runContractRequest(/* signal 控制规则页卡券读取的取消和超时。 */ signal => contractClient.GET('/api/v1/cards', { signal }), options) as unknown as Promise<Card[]>;

/** 自动化规则商品选择器读取商品索引。 */
export const getItems = async (accountID?: string, options?: RequestControlOptions): Promise<Item[]> => runContractRequest(/* signal 控制规则页商品读取的取消和超时。 */ signal => contractClient.GET('/api/v1/items', { params: { query: { cookie_id: accountID } }, signal }), options) as unknown as Promise<Item[]>;

/**
 * 规则编辑器读取商品在闲鱼的全部规格组合。每次调用对应一次平台请求，只能由选中商品或点击按钮触发，
 * 不得在列表加载时调用。类目不支持时把“修改库存”类提示换成规则编辑器可执行的说明。
 */
export const getItemSkuSpecs = async (cookieId: string, itemId: string, options?: RequestControlOptions): Promise<ItemSkuSpecs> => {
  try {
    // response 是商品库存接口的成功响应，只取其中的规格字段。
    const response = await runContractRequest(/* signal 控制商品规格读取的取消和超时。 */ signal => contractClient.GET('/api/v1/items/{cookie_id}/{item_id}/stock', {
      params: { path: { cookie_id: cookieId, item_id: itemId } },
      signal,
    }), options);
    return {
      multiSpec: response.data.multi_spec,
      skus: response.data.skus.map(/* sku 是平台返回的一行规格。 */ sku => ({ specName: sku.spec_name, specValue: sku.spec_value, label: sku.label, priceCents: sku.price_cents })),
    };
  } catch (error /* error 是读取失败原因，账号受限和类目不支持转换为明确的错误，其余原样抛出。 */) {
    if (error instanceof ApiError && (error.code === 'platform_risk_verification' || error.code === 'platform_session_expired')) throw new SkuReadBlockedError(error.message, { cause: error });
    if (error instanceof ApiError && error.code === 'item_edit_unsupported') throw new Error('该商品类目暂不支持读取规格，请手动填写', { cause: error });
    throw error;
  }
};

/** 自动化动作编辑器读取当前用户的发货模板。 */
export const getDeliveryTemplates = async (options?: RequestControlOptions): Promise<DeliveryTemplate[]> => {
  // response 保存模板列表接口的成功响应。
  const response = await runContractRequest(/* signal 控制规则页发货模板读取的取消和超时。 */ signal => contractClient.GET('/api/v1/delivery-templates', { signal }), options);
  return (response.data || []).map(/* item 是服务端返回的模板 DTO。 */ item => ({ ...item, custom_keys: Array.isArray(item.custom_keys) ? item.custom_keys : [] })) as DeliveryTemplate[];
};

/** 发货模板编辑器创建模板。 */
export const createDeliveryTemplate = async (payload: DeliveryTemplateWritePayload): Promise<{ id?: number }> =>
  runContractRequest(/* signal 控制发货模板创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/delivery-templates', { body: payload, signal }));

/** 发货模板编辑器更新模板。 */
export const updateDeliveryTemplate = async (id: number, payload: DeliveryTemplateWritePayload): Promise<{ success: boolean }> =>
  runContractRequest(/* signal 控制发货模板更新请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/delivery-templates/{template_id}', { params: { path: { template_id: String(id) } }, body: payload, signal }));

/** 发货模板编辑器删除模板。 */
export const deleteDeliveryTemplate = async (id: number): Promise<{ success: boolean }> =>
  runContractRequest(/* signal 控制发货模板删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/delivery-templates/{template_id}', { params: { path: { template_id: String(id) } }, signal }));
/** 动作配置中与规则自定义变量相关的最小读取结构。 */
interface CustomVariableConfig {
  /** 传给发货模板的自定义字符串键值表。 */
  custom_variables?: unknown;
}

/** 模板绑定请求 DTO，保留请求使用 key、响应使用 variable_key 的契约差异。 */
interface AutomationTemplateBindingRequestPayload {
  /** 请求绑定的模板变量键。 */
  key: string;
  /** 绑定的卡密库存 ID。 */
  card_id: number;
  /** 每件订单取出的卡密数量。 */
  delivery_count: number;
}

/** 自动化动作请求的本地 transport DTO，明确模板绑定使用 key 字段。 */
interface AutomationActionRequestPayload {
  /** 更新时保留的既有动作 ID；新动作不携带该字段。 */
  id?: number;
  /** 动作类型。 */
  action_type: string;
  /** 普通卡券动作使用的库存 ID。 */
  card_id: number;
  /** 普通卡券动作的发货数量。 */
  delivery_count: number;
  /** 文本动作正文。 */
  message_template: string;
  /** 动作延迟秒数。 */
  delay_seconds: number;
  /** 动作扩展配置 JSON。 */
  config_json: string;
  /** 动作是否启用。 */
  enabled: boolean;
  /** 动作执行顺序。 */
  sort_order: number;
  /** 模板发货动作使用的模板 ID。 */
  delivery_template_id: number;
  /** 模板变量绑定请求列表。 */
  template_bindings: AutomationTemplateBindingRequestPayload[];
  /** 模板自定义变量键值表。 */
  custom_variables: Record<string, string>;
}

/** 自动化规则请求的本地 transport DTO，隔离规则 UI 模型与 OpenAPI 请求字段。 */
interface AutomationRuleRequestPayload {
  /** 规则绑定的账号标识。 */
  cookie_id: string;
  /** 规则匹配的商品标识。 */
  item_id: string;
  /** 规则名称。 */
  name: string;
  /** 规则触发类型。 */
  trigger_type: string;
  /** 规则是否启用。 */
  enabled: boolean;
  /** 规则优先级。 */
  priority: number;
  /** 规则扩展配置 JSON。 */
  config_json: string;
  /** 规则动作请求列表。 */
  actions: AutomationActionRequestPayload[];
}

/** 将自动化规则响应中的模板绑定 DTO 归一为规则页使用的 UI 模型。 */
const normalizeTemplateBindings = (raw: unknown): DeliveryTemplateBinding[] => {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap(/* item 是服务端返回的单个模板绑定 DTO。 */ item => {
    if (!item || typeof item !== 'object' || Array.isArray(item)) return [];
    // dto 保存经过对象边界检查的服务端模板绑定字段集合。
    const dto = item as Record<string, unknown>;
    // variableKey 保存服务端响应中的模板变量键；缺失时丢弃该绑定以避免伪造 UI 状态。
    const variableKey = typeof dto.variable_key === 'string' ? dto.variable_key : '';
		// cardID、deliveryCount 保存模板绑定对应的库存主键和每件订单取货份数。
		const cardID = Number(dto.card_id || 0);
		// deliveryCount 保存每件订单为该模板变量准备的卡券份数。
		const deliveryCount = Number(dto.delivery_count || 1);
    if (!variableKey || !Number.isFinite(cardID) || !Number.isFinite(deliveryCount)) return [];
    return [{ variable_key: variableKey, card_id: cardID, delivery_count: deliveryCount }];
  });
};

/** 将规则页模板绑定 UI 模型序列化为 OpenAPI 请求要求的 key 字段。 */
const serializeTemplateBindings = (bindings?: DeliveryTemplateBinding[]) =>
  (bindings || []).map(/* binding 是当前待提交的模板变量绑定 UI 模型。 */ binding => ({
    key: binding.variable_key,
    card_id: binding.card_id,
    delivery_count: binding.delivery_count,
  }));

// parseCustomVariables 从动作配置中恢复规则页保存的自定义字符串键值表。
const parseCustomVariables = (raw?: string): Record<string, string> => {
  // config 保存动作配置 JSON 对象。
  let config: unknown;
  try {
    config = JSON.parse(raw || '{}');
  } catch {
    return {};
  }
  if (!config || typeof config !== 'object' || Array.isArray(config)) return {};
  // values 保存配置中的自定义变量候选值。
  const values = (config as CustomVariableConfig).custom_variables;
  if (values && typeof values === 'object' && !Array.isArray(values)) {
    // result 保存经过字符串过滤的自定义变量键值表。
    const result: Record<string, string> = {};
    Object.entries(values).forEach(/* entry 保存一个自定义变量键值对，用于拆分和过滤响应字段。 */ entry => {
      // key 保存当前自定义变量键。
      const key = entry[0];
      // value 保存当前自定义变量的字符串候选值。
      const value = entry[1];
      if (typeof value === 'string') result[key] = value;
    });
    return result;
  }
  if (Array.isArray(values)) {
    // legacyResult 保存历史数组格式转换后的兼容键值表。
    return Object.fromEntries(values.filter(/* value 是历史数组中的字符串候选值。 */ (value: unknown): value is string => typeof value === 'string').map(/* valueIndex 保存历史数组值及其兼容键名。 */ (value, valueIndex) => [String(valueIndex), value]));
  }
  return {};
};

// Rules - 自动化规则
const normalizeShippingRules = (rules: any[]): ShippingRule[] => rules.map(/* 当前回调用于处理集合元素或接口响应。 */ (item: any) => ({
        id: String(item.id),
        name: item.name || '',
        trigger_type: item.trigger_type || 'order_paid',
        item_keyword: item.item_title || item.item_id || '',
        cookie_id: item.cookie_id || '',
        item_id: item.item_id || '',
        item_title: item.item_title || '',
        card_group_id: Number((item.actions || []).find(/* 当前回调用于处理集合元素或接口响应。 */ (a: any) => a.action_type === 'send_card' || a.action_type === 'send_template')?.card_id || 0),
        card_group_name: (item.actions || []).find(/* 当前回调用于处理集合元素或接口响应。 */ (a: any) => a.action_type === 'send_card')?.card_name || '',
        priority: item.priority || 100,
        enabled: item.enabled || false,
        config_json: item.config_json || '{}',
        actions: (item.actions || []).map(/* 当前回调用于处理集合元素或接口响应。 */ (action: any) => ({
          id: action.id ? String(action.id) : undefined,
          action_type: action.action_type,
          card_id: Number(action.card_id || 0),
          card_name: action.card_name || '',
          delivery_count: Number(action.delivery_count || 1),
          message_template: action.message_template || '',
          delay_seconds: Number(action.delay_seconds || 0),
          config_json: action.config_json || '{}',
          enabled: action.enabled !== false,
          sort_order: Number(action.sort_order || 0),
          delivery_template_id: Number(action.delivery_template_id || 0),
          delivery_template_name: action.delivery_template_name || '',
          template_keys: Array.isArray(action.template_keys) ? action.template_keys : [],
          template_bindings: normalizeTemplateBindings(action.template_bindings),
          custom_variables: action.custom_variables && typeof action.custom_variables === 'object' && !Array.isArray(action.custom_variables) ? action.custom_variables as Record<string, string> : {},
        })),
        variants: (item.actions || [])
          .filter(/* 当前回调用于处理集合元素或接口响应。 */ (action: any) => action.action_type === 'send_card' || action.action_type === 'send_template')
          .map(/* 当前回调用于处理集合元素或接口响应。 */ (action: any) => {
            // cfg 动作配置，用于当前 API 处理流程。
            let cfg: any = {};
            try { cfg = JSON.parse(action.config_json || '{}'); } catch {}
            return {
              id: action.id ? String(action.id) : undefined,
              spec_name: cfg.spec_name || '',
              spec_value: cfg.spec_value || '',
              card_id: Number(action.card_id || 0),
              card_name: action.card_name || '',
              delivery_count: Number(action.delivery_count || 1),
              enabled: action.enabled !== false,
              delay_override: cfg.delay_override === true,
              delay_seconds: Number(action.delay_seconds || 0),
              config_json: action.config_json || '{}',
              delivery_mode: action.action_type === 'send_template' ? 'template' : 'card',
              delivery_template_id: Number(action.delivery_template_id || 0),
              template_bindings: normalizeTemplateBindings(action.template_bindings),
              custom_variables: parseCustomVariables(action.config_json),
            };
          }),
    }));

// getShippingRules 读取发货规则列表。
export const getShippingRules = async (): Promise<ShippingRule[]> => {
    // res 接口响应结果，用于当前 API 处理流程。
    const res = await runContractRequest(/* signal 控制自动化规则列表读取的取消和超时。 */ signal => contractClient.GET('/api/v1/automation-rules', { signal })) as unknown;
    // rules 规则列表，用于当前 API 处理流程。
    const rules = collectionFrom<AutomationRuleResponse>(res, ['data', 'rules', 'items']);
    return normalizeShippingRules(rules);
}

export interface ShippingRuleListParams {
  /** cookieId 表示登录凭证标识。 */ cookieId?: string;
  /** triggerType 表示触发类型。 */ triggerType?: AutomationTriggerType | '';
  /** enabled 表示启用状态。 */ enabled?: boolean;
  /** search 表示搜索条件。 */ search?: string;
  /** page 表示页码。 */ page?: number;
  /** pageSize 表示每页数量。 */ pageSize?: number;
}

// getShippingRulesPage 分页读取发货规则。
export const getShippingRulesPage = async ({
  cookieId,
  triggerType,
  enabled,
  search,
  page: requestedPage = 1,
  pageSize = 10,
}: ShippingRuleListParams = {}): Promise<PaginatedResponse<ShippingRule>> => {
  // res 接口响应结果，用于当前 API 处理流程。
  const response = await runContractRequest(/* signal 控制自动化规则分页读取的取消和超时。 */ signal => contractClient.GET('/api/v1/automation-rules', { params: { query: { page: requestedPage, page_size: pageSize, cookie_id: cookieId, trigger_type: triggerType, enabled, search: search?.trim() } }, signal })) as unknown;
  // rules 规则列表，用于当前 API 处理流程。
  // page 是兼容直接分页对象和 data 包裹后的分页元数据。
  const pageMeta = objectFrom<Partial<AutomationRulePageResponse>>(response, ['data', 'result']) || {};
  // rules 是归一化后的自动化规则列表。
  const rules = normalizeShippingRules(collectionFrom<AutomationRuleResponse>(response, ['data', 'rules', 'items']));
  return {
    success: true,
    data: rules,
    total: Number(pageMeta.total ?? rules.length),
    page: Number(pageMeta.page ?? requestedPage),
    page_size: Number(pageMeta.page_size ?? pageSize),
    total_pages: Number(pageMeta.total_pages ?? (rules.length ? 1 : 0)),
    trigger_counts: Object.fromEntries(
      Object.entries(pageMeta.trigger_counts || {}).map(/* 当前回调用于处理集合元素或接口响应。 */ ([key, value]) => [key, Number(value)]),
    ),
  };
}

// orderAutomationActions 构建订单自动化动作；confirmEnabled 是付款规则确认发货动作的启用状态，停用表示由 Agent 或 API 交付后再确认。
const orderAutomationActions = (triggerType: string, actions: AutomationAction[], confirmEnabled: boolean) => {
    if (triggerType !== 'order_paid') {
      return actions.map(/* 当前回调用于处理集合元素或接口响应。 */ (action, index) => ({ ...action, sort_order: action.sort_order || index + 1 }));
    }
    // sendCards 发送Cards。
    const deliveryActions = actions
      .filter(/* 当前回调用于处理集合元素或接口响应。 */ action => action.action_type === 'send_card' || action.action_type === 'send_template')
      .map(/* 当前回调用于处理集合元素或接口响应。 */ (action, index) => ({ ...action, sort_order: index + 1 }));
    // others 其他动作列表，用于当前 API 处理流程。
    const others = actions.filter(/* 当前回调用于处理集合元素或接口响应。 */ action => action.action_type !== 'send_card' && action.action_type !== 'send_template' && action.action_type !== 'confirm_shipment');
    return [
      ...deliveryActions,
      ...others.map(/* 当前回调用于处理集合元素或接口响应。 */ (action, index) => ({ ...action, sort_order: deliveryActions.length + index + 1 })),
      { action_type: 'confirm_shipment' as const, enabled: confirmEnabled, sort_order: deliveryActions.length + others.length + 1 },
    ];
};

// updateShippingRule 更新发货规则。
export const updateShippingRule = async (rule: Partial<ShippingRule>): Promise<OperationResponse | MutationIDResponse> => {
    // triggerType 触发类型，用于当前 API 处理流程。
    const triggerType = rule.trigger_type || 'order_paid';
    // triggerName 触发名称，用于当前 API 处理流程。
    const triggerName: Record<string, string> = {
      order_created: '拍下未付款自动改价',
      order_paid: '付款后自动发货',
      buyer_reviewed: '评价后发送赠品',
      review_missing_timeout: '超时未评价求评价',
    };
    // generatedName 生成d名称。
    const generatedName = [
      triggerName[triggerType] || '自动化规则',
      rule.item_title || rule.item_id || rule.cookie_id || '',
    ].filter(Boolean).join(' - ');
    // preservedNonCardActions 保留的非卡密动作，用于当前 API 处理流程。
    const preservedNonCardActions = (rule.actions || []).filter(/* 当前回调用于处理集合元素或接口响应。 */ action => action.action_type !== 'send_card' && action.action_type !== 'send_template' && action.action_type !== 'confirm_shipment');
    // baseActions 基础动作列表，用于当前 API 处理流程。
    const baseActions: AutomationAction[] = rule.variants && rule.variants.length > 0
      ? [...rule.variants.map(/* 当前回调用于处理集合元素或接口响应。 */ (variant, index) => ({
            id: variant.id,
            action_type: variant.delivery_mode === 'template' ? 'send_template' as const : 'send_card' as const,
            card_id: variant.card_id,
            delivery_template_id: variant.delivery_template_id,
            template_bindings: variant.template_bindings,
            delivery_count: variant.delivery_count || 1,
            enabled: variant.enabled !== false,
            sort_order: index + 1,
            delay_seconds: variant.delay_seconds || 0,
            custom_variables: variant.custom_variables || {},
            config_json: JSON.stringify({
              spec_name: variant.spec_name || '',
              spec_value: variant.spec_value || '',
              delay_override: variant.delay_override === true,
              custom_variables: variant.custom_variables && typeof variant.custom_variables === 'object' && !Array.isArray(variant.custom_variables) ? variant.custom_variables : {},
            }),
		  })), ...preservedNonCardActions]
      : (rule.actions && rule.actions.length > 0 ? rule.actions : [{
          action_type: 'send_card' as const,
          card_id: rule.card_group_id || 0,
          delivery_count: 1,
          enabled: true,
          sort_order: 1,
        }]);
    // actions 动作列表，用于当前 API 处理流程。
    // confirmEnabled 沿用规则原有选择：多规格保存会重建动作，必须从 rule.actions 读取；没有确认动作时默认启用。
    const confirmEnabled = !(rule.actions || []).some(/* action 是规则原有动作。 */ action => action.action_type === 'confirm_shipment' && action.enabled === false);
    const actions = orderAutomationActions(triggerType, baseActions, confirmEnabled);
    // payload 请求载荷，用于当前 API 处理流程。
    const payload: AutomationRuleRequestPayload = {
        cookie_id: rule.cookie_id || '',
        item_id: rule.item_id || '',
        name: (rule.name || '').trim() || generatedName || '自动化规则',
        trigger_type: triggerType,
        enabled: rule.enabled ?? true,
        priority: rule.priority || 100,
        config_json: rule.config_json || '{}',
        actions: actions.map(/* 当前回调用于处理集合元素或接口响应。 */ (action, index) => ({
          id: action.id ? Number(action.id) : undefined,
          action_type: action.action_type,
          card_id: action.card_id || 0,
          delivery_count: action.delivery_count || 1,
          message_template: action.message_template || '',
          delay_seconds: action.delay_seconds || 0,
        config_json: action.config_json || '{}',
          enabled: action.enabled !== false,
          sort_order: action.sort_order || index + 1,
          delivery_template_id: action.delivery_template_id || 0,
          template_bindings: serializeTemplateBindings(action.template_bindings),
          custom_variables: action.custom_variables && typeof action.custom_variables === 'object' && !Array.isArray(action.custom_variables) ? action.custom_variables : {},
        })),
    };
    return rule.id
      ? runContractRequest(/* signal 控制自动化规则更新请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/automation-rules/{rule_id}', { params: { path: { rule_id: String(rule.id) } }, body: payload, signal }))
      : runContractRequest(/* signal 控制自动化规则创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/automation-rules', { body: payload, signal }));
}

// deleteShippingRule 删除发货规则。
export const deleteShippingRule = async (id: string): Promise<OperationResponse> => runContractRequest(/* signal 控制自动化规则删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/automation-rules/{rule_id}', { params: { path: { rule_id: id } }, signal }));

export interface AutomationRunIssue {
  /** id 表示标识。 */ id: number;
  /** cookie_id 表示登录凭证标识。 */ cookie_id: string;
  /** order_id 表示订单标识。 */ order_id: string;
  /** trigger_type 表示触发条件类型。 */ trigger_type: string;
  /** error_message 保存自动化运行失败的可展示说明，不包含账号凭证。 */ error_message: string;
  /** issue_kind 表示问题类型。 */ issue_kind: 'external_result_unknown' | 'invalid_snapshot' | 'rule_unavailable' | 'partial_failure' | 'execution_failed';
  /** allowed_resolutions 表示允许的解决方式。 */ allowed_resolutions: Array<'continue' | 'retry' | 'cancel'>;
  /** action_cursor 表示动作游标。 */ action_cursor: number;
  /** sent_count 表示已发送数量。 */ sent_count: number;
  /** updated_at 表示最后更新时间。 */ updated_at: string;
  /** rule_deleted 表示规则已随商品删除，此时只能终止。 */ rule_deleted: boolean;
}

export interface DeferredAutomationIssue {
  /** id 表示标识。 */ id: number;
  /** cookie_id 表示登录凭证标识。 */ cookie_id: string;
  /** trigger_type 表示触发条件类型。 */ trigger_type: string;
  /** error_message 保存延迟自动化任务的失败说明，不包含账号凭证。 */ error_message: string;
  /** attempt_count 表示尝试次数。 */ attempt_count: number;
  /** updated_at 表示最后更新时间。 */ updated_at: string;
}

// getAutomationIssues 读取自动化问题列表。
export const getAutomationIssues = async (): Promise<{ /** runs 表示运行记录。 */ runs: AutomationRunIssue[]; /** pending_tasks 表示待处理任务列表。 */ pending_tasks: DeferredAutomationIssue[] }> => {
  // response 是兼容直接问题对象、data 包裹和 null 的自动化问题响应。
  const response = await runContractRequest(/* signal 控制自动化问题读取的取消和超时。 */ signal => contractClient.GET('/api/v1/automation-issues', { signal })) as unknown;
  // result 是去除历史包裹后的自动化问题对象。
  const result = objectFrom<Partial<AutomationIssuesEnvelope>>(response, ['data', 'result']) || {};
  return {
    runs: Array.isArray(result?.runs) ? result.runs : [],
    pending_tasks: Array.isArray(result?.pending_tasks) ? result.pending_tasks : [],
  };
};

// resolveAutomationRun 处理自动化运行记录。
export const resolveAutomationRun = async (id: number, resolution: 'continue' | 'retry' | 'cancel'): Promise<OperationResponse> =>
  runContractRequest(/* signal 控制自动化运行处理请求的取消和超时。 */ signal => contractClient.POST('/api/v1/automation-runs/{run_id}/resolve', { params: { path: { run_id: String(id) } }, body: { resolution } as never, signal }));

// resolveDeferredAutomationTask 处理延迟自动化任务。
export const resolveDeferredAutomationTask = async (id: number, resolution: 'retry' | 'dismiss'): Promise<OperationResponse> =>
  runContractRequest(/* signal 控制待处理自动化任务请求的取消和超时。 */ signal => contractClient.POST('/api/v1/automation-pending-tasks/{task_id}/resolve', { params: { path: { task_id: String(id) } }, body: { resolution } as never, signal }));

type KeywordRowPayload = {
    /** 规则稳定标识。 */
    id: string;
    /** 兼容旧接口的首个表达式。 */
    keyword: string;
    /** 按 OR 语义匹配的表达式集合。 */
    expressions: string[];
    /** 归一后的匹配模式。 */
    match_type: ReplyMatchType;
    /** 回复内容。 */
    reply: string;
    /** 单条规则关联商品的首项，用于兼容旧调用方。 */
    item_id: string;
    /** 单条规则关联的商品标识集合；空集合表示账号级回复。 */
    item_ids: string[];
    /** 规则回复类型。 */
    type: 'text' | 'image';
    /** 图片回复地址。 */
    image_url: string;
    /** 图片库图片主键；0 表示未使用。 */
    library_image_id: number;
    /** 命中时是否通知人工客服；旧后端缺失时为 false。 */
    notify_manual: boolean;
};

// normalizeKeywordExpressions 归一化服务端关键词表达式，并为历史单关键词响应提供回退值。
const normalizeKeywordExpressions = (item: any): string[] => {
    // rawExpressions 保存新接口集合或由旧 keyword 构成的兼容集合。
    const rawExpressions = Array.isArray(item?.expressions) ? item.expressions : [item?.keyword];
    // expressions 保存去除空白、去重后的可编辑表达式。
    const expressions: string[] = [];
    for (const /* rawExpression 是当前待归一化的服务端表达式。 */ rawExpression of rawExpressions) {
        // expression 保存去除首尾空白后的表达式文本。
        const expression = typeof rawExpression === 'string' ? rawExpression.trim() : '';
        if (expression && !expressions.includes(expression)) expressions.push(expression);
    }
    if (expressions.length > 0) return expressions;
    // legacyKeyword 保存历史响应中仍可编辑的单关键词。
    const legacyKeyword = typeof item?.keyword === 'string' ? item.keyword.trim() : '';
    return legacyKeyword ? [legacyKeyword] : [''];
};

// normalizeReplyMatchType 将历史 fuzzy/exact/空值统一映射为当前 UI 的 contains。
const normalizeReplyMatchType = (value: unknown): ReplyMatchType => value === 'regexp' ? 'regexp' : 'contains';

// normalizeItemIDList 归一化单条规则关联的商品标识集合。
// 服务端以集合字段表达一条规则的多商品关联，缺少集合字段的历史响应回退单值。
const normalizeItemIDList = (item: any): string[] => {
    // rawIDs 保存服务端可能返回的商品标识集合。
    const rawIDs = Array.isArray(item?.item_ids) ? item.item_ids : [];
    // result 保存去重且去除空白后的商品标识集合。
    const result: string[] = [];
    // candidate 表示当前待判定的商品标识候选。
    for (const /* candidate 是当前待去重规整的服务端商品标识。 */ candidate of rawIDs) {
        // itemID 是去除首尾空白后的商品标识。
        const itemID = typeof candidate === 'string' ? candidate.trim() : '';
        if (itemID && !result.includes(itemID)) result.push(itemID);
    }
    // legacyID 是旧响应中的单值商品标识，仅在集合为空时回退使用。
    const legacyID = typeof item?.item_id === 'string' ? item.item_id.trim() : '';
    if (result.length === 0 && legacyID) result.push(legacyID);
    return result;
};

// normalizeKeywordRow 归一化关键词规则，保留多表达式、匹配模式和商品兼容字段。
const normalizeKeywordRow = (item: any): KeywordRowPayload => {
    // expressions 是服务端表达式集合，历史响应缺失时由 keyword 回退。
    const expressions = normalizeKeywordExpressions(item);
    // itemIDs 是归一化后的关联商品标识集合。
    const itemIDs = normalizeItemIDList(item);
    return {
        id: String(item?.id || ''),
        keyword: expressions[0] || '',
        expressions,
        match_type: normalizeReplyMatchType(item?.match_type),
        reply: typeof item?.reply === 'string' ? item.reply : '',
        item_id: itemIDs[0] || '',
        item_ids: itemIDs,
        type: item?.type === 'image' ? 'image' : 'text',
        image_url: typeof item?.image_url === 'string' ? item.image_url : '',
        library_image_id: typeof item?.library_image_id === 'number' ? item.library_image_id : 0,
        notify_manual: item?.notify_manual === true,
    };
};

// getKeywordRowsWithType 读取带类型的关键词规则。
const getKeywordRowsWithType = async (cookieId: string): Promise<KeywordRowPayload[]> => {
    // existing 保存服务端返回的关键词规则响应。
    const existing = await runContractRequest(/* signal 控制关键词规则读取的取消和超时。 */ signal => contractClient.GET('/api/v1/reply-rules/{cid}/typed', { params: { path: { cid: cookieId } }, signal })) as unknown;
    return collectionFrom<KeywordTypedResponse>(existing, ['data', 'items', 'rules']).map(/* item 是服务端返回的单条关键词规则。 */ item => normalizeKeywordRow(item));
};

// getReplyRules 读取回复规则并输出当前 UI 所需的兼容模型。
export const getReplyRules = async (cookieId?: string): Promise<ReplyRule[]> => {
    if (!cookieId) return [];
    // keywords 保存当前账号的多表达式关键词规则。
    const keywords = await getKeywordRowsWithType(cookieId);
    return keywords.map(/* item 是已归一化的关键词规则行。 */ item => ({
        id: item.id,
        keyword: item.keyword || item.expressions[0] || '',
        expressions: item.expressions.length ? item.expressions : [item.keyword || ''],
        match_type: item.match_type,
        reply_content: item.reply || '',
        enabled: true,
        item_id: item.item_id || '',
        item_ids: Array.isArray(item.item_ids) ? item.item_ids : [],
        type: item.type === 'image' ? 'image' : 'text',
        image_url: item.image_url || '',
        library_image_id: item.library_image_id || 0,
        notify_manual: item.notify_manual,
    }));
};

// resolveReplyRuleExpressions 解析规则草稿中的表达式集合并回退兼容单关键词。
const resolveReplyRuleExpressions = (rule: Partial<ReplyRule>): string[] => {
    // rawExpressions 保存新字段或旧 keyword 构成的表达式输入。
    const rawExpressions = Array.isArray(rule.expressions) ? rule.expressions : [rule.keyword || ''];
    // result 保存去除空白和重复项后的请求表达式。
    const result: string[] = [];
    for (const /* candidate 是当前待提交的表达式草稿。 */ candidate of rawExpressions) {
        // expression 是当前表达式的规范化文本。
        const expression = typeof candidate === 'string' ? candidate.trim() : '';
        if (expression && !result.includes(expression)) result.push(expression);
    }
    if (result.length === 0) {
        // legacyKeyword 保存空表达式集合时的兼容单关键词。
        const legacyKeyword = typeof rule.keyword === 'string' ? rule.keyword.trim() : '';
        if (legacyKeyword) result.push(legacyKeyword);
    }
    return result.length ? result : [''];
};

// resolveReplyRuleItemIDs 解析规则草稿的关联商品集合，优先使用多值集合并回退兼容单值。
const resolveReplyRuleItemIDs = (rule: Partial<ReplyRule>): string[] => {
    // result 保存去重且去除空白后的关联商品标识集合。
    const result: string[] = [];
    // candidate 表示当前待判定的商品标识候选。
    for (const /* candidate 是当前待去重规整的草稿商品标识。 */ candidate of rule.item_ids || []) {
        // itemID 是去除首尾空白后的商品标识。
        const itemID = typeof candidate === 'string' ? candidate.trim() : '';
        if (itemID && !result.includes(itemID)) result.push(itemID);
    }
    // legacyID 是兼容单值字段中的商品标识，仅在集合为空时回退使用。
    const legacyID = rule.item_id?.trim();
    if (result.length === 0 && legacyID) result.push(legacyID);
    return result;
};

// updateReplyRule 更新回复规则，并同时提交多表达式和匹配模式。
export const updateReplyRule = async (rule: Partial<ReplyRule>, cookieId: string): Promise<OperationResponse> => {
    // type 保存当前规则的文字或图片回复类型。
    const type = rule.type || 'text';
    // expressions 保存兼容旧 keyword 后的规范化表达式集合。
    const expressions = resolveReplyRuleExpressions(rule);
    // itemIDs 是当前草稿需要关联的商品标识集合。
    const itemIDs = resolveReplyRuleItemIDs(rule);
    // payload 是同时兼容旧字段和新多表达式字段的请求载荷。
    const payload = {
        keyword: expressions[0] || '',
        expressions,
        match_type: normalizeReplyMatchType(rule.match_type),
        reply: type === 'text' ? (rule.reply_content || '') : '',
        item_id: itemIDs[0] || '',
        item_ids: itemIDs,
        type,
        image_url: type === 'image' && !rule.library_image_id ? (rule.image_url || '') : '',
        library_image_id: type === 'image' ? (rule.library_image_id || 0) : 0,
        notify_manual: rule.notify_manual === true,
    };
    return rule.id
        ? runContractRequest(/* signal 控制关键词规则更新请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/reply-rules/{cid}/typed/{id}', { params: { path: { cid: cookieId, id: String(rule.id) } }, body: payload as never, signal }))
        : runContractRequest(/* signal 控制关键词规则创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/reply-rules/{cid}/items', { params: { path: { cid: cookieId } }, body: payload as never, signal }));
};

// deleteReplyRule 删除回复规则。
export const deleteReplyRule = async (id: string, cookieId: string): Promise<OperationResponse> => {
	return runContractRequest(/* signal 控制关键词规则删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/reply-rules/{cid}/typed/{id}', { params: { path: { cid: cookieId, id } }, signal }));
}


// Default Reply
// getDefaultReplies 读取默认回复列表。
export const getDefaultReplies = async (): Promise<Record<string, DefaultReplyResponse>> => {
	const response = await runContractRequest(/* signal 控制默认回复列表读取的取消和超时。 */ signal => contractClient.GET('/api/v1/default-replies', { signal })) as unknown;
	// replies 是兼容直接映射、data 包裹和 null 的默认回复索引。
	return objectFrom<Record<string, DefaultReplyResponse>>(response, ['data', 'replies', 'items']) || {};
};

// getDefaultReply 读取默认回复。
export const getDefaultReply = async (cookieId: string): Promise<DefaultReply> => {
	// result 接口响应结果，用于当前 API 处理流程。
  const response = await runContractRequest(/* signal 控制默认回复读取的取消和超时。 */ signal => contractClient.GET('/api/v1/default-replies/{cid}', { params: { path: { cid: cookieId } }, signal })) as unknown;
  // result 是兼容直接默认回复和 data 包裹后的对象。
  const result = objectFrom<Partial<DefaultReplyResponse>>(response, ['data', 'result']) || {};
  return {
    cookie_id: cookieId,
    enabled: result.enabled || false,
    reply_content: result.reply_content || '',
    reply_once: result.reply_once || false,
    reply_image_url: result.reply_image_url || '',
    reply_library_image_id: result.reply_library_image_id || 0
  };
};

// updateDefaultReply 更新默认回复。
export const updateDefaultReply = async (cookieId: string, data: Partial<DefaultReply>): Promise<OperationResponse> => {
  return runContractRequest(/* signal 控制默认回复更新请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/default-replies/{cid}', { params: { path: { cid: cookieId }, }, body: {
    enabled: data.enabled ?? false,
    reply_content: data.reply_content || '',
    reply_once: data.reply_once ?? false,
    reply_image_url: data.reply_library_image_id ? '' : (data.reply_image_url || ''),
    reply_library_image_id: data.reply_library_image_id || 0
  } as never, signal }));
};

// deleteDefaultReply 删除默认回复。
export const deleteDefaultReply = async (cookieId: string): Promise<OperationResponse> => {
	return runContractRequest(/* signal 控制默认回复删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/default-replies/{cid}', { params: { path: { cid: cookieId } }, signal }));
};

// clearDefaultReplyRecords 清理默认回复记录。
export const clearDefaultReplyRecords = async (cookieId: string): Promise<OperationResponse> => {
	return runContractRequest(/* signal 控制默认回复记录清理请求的取消和超时。 */ signal => contractClient.POST('/api/v1/default-replies/{cid}/clear-records', { params: { path: { cid: cookieId } }, body: {} as never, signal }));
};

// Item Greeting
// normalizeItemGreeting 把服务端规则 DTO 归一为 UI 模型，缺失字段使用安全默认值。
const normalizeItemGreeting = (raw: unknown): ItemGreetingRule => {
  // dto 是待归一的原始规则对象。
  const dto = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  return {
    id: typeof dto.id === 'number' ? dto.id : 0,
    cookie_id: typeof dto.cookie_id === 'string' ? dto.cookie_id : '',
    name: typeof dto.name === 'string' ? dto.name : '',
    enabled: dto.enabled === true,
    reply_content: typeof dto.reply_content === 'string' ? dto.reply_content : '',
    reply_image_url: typeof dto.reply_image_url === 'string' ? dto.reply_image_url : '',
    reply_library_image_id: typeof dto.reply_library_image_id === 'number' ? dto.reply_library_image_id : 0,
    item_ids: Array.isArray(dto.item_ids) ? dto.item_ids.filter(/* itemID 是服务端返回的商品标识。 */ (itemID): itemID is string => typeof itemID === 'string') : [],
  };
};

// getItemGreetings 读取商品首次回复规则；accountID 为空时返回当前用户全部账号的规则。
export const getItemGreetings = async (accountID?: string, options?: RequestControlOptions): Promise<ItemGreetingRule[]> => {
  // response 保存规则列表接口的成功响应。
  const response = await runContractRequest(/* signal 控制首次回复规则读取的取消和超时。 */ signal => contractClient.GET('/api/v1/reply-rules/greetings', { params: { query: { cookie_id: accountID || undefined } }, signal }), options) as unknown;
  return collectionFrom<unknown>(response, ['data', 'items', 'rules']).map(normalizeItemGreeting);
};

// saveItemGreeting 创建（id 为 0）或更新商品首次回复规则，返回服务端确认的规则。
export const saveItemGreeting = async (rule: ItemGreetingRule): Promise<ItemGreetingRule> => {
  // body 是创建和更新共用的请求载荷。
  const body = { cookie_id: rule.cookie_id, name: rule.name, enabled: rule.enabled, reply_content: rule.reply_content, reply_image_url: rule.reply_library_image_id ? '' : rule.reply_image_url, reply_library_image_id: rule.reply_library_image_id, item_ids: rule.item_ids };
  // response 保存写入接口返回的规则。
  const response = rule.id
    ? await runContractRequest(/* signal 控制首次回复规则更新请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/reply-rules/greetings/{id}', { params: { path: { id: rule.id } }, body, signal }))
    : await runContractRequest(/* signal 控制首次回复规则创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/reply-rules/greetings', { body, signal }));
  return normalizeItemGreeting(response);
};

// deleteItemGreeting 删除商品首次回复规则。
export const deleteItemGreeting = async (id: number): Promise<OperationResponse> =>
  runContractRequest(/* signal 控制首次回复规则删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/reply-rules/greetings/{id}', { params: { path: { id } }, signal }));

// clearItemGreetingRecords 清空账号的首次回复发送记录，使买家下次咨询时重新触发。
export const clearItemGreetingRecords = async (cookieID: string): Promise<OperationResponse> =>
  runContractRequest(/* signal 控制首次回复记录清理请求的取消和超时。 */ signal => contractClient.POST('/api/v1/reply-rules/greetings/clear-records/{cookie_id}', { params: { path: { cookie_id: cookieID } }, body: {} as never, signal }));

// AGENT_REPLY_TEST_STATUSES 是连接测试允许的诊断状态，未知值按不可达处理。
const AGENT_REPLY_TEST_STATUSES: readonly AgentReplyTestStatus[] = ['ok', 'http_error', 'invalid_response', 'unreachable'];

// AGENT_REPLY_PROTOCOLS 是允许的回复协议，未知值按历史默认 v1 处理。
const AGENT_REPLY_PROTOCOLS: readonly AgentReplyProtocol[] = ['v1', 'openai', 'anthropic', 'dify', 'fastgpt'];

// normalizeAgentReplySettings 把服务端配置 DTO 归一为 UI 模型，缺失字段使用与后端一致的默认值。
const normalizeAgentReplySettings = (raw: unknown, accountID: string): AgentReplySettings => {
  // dto 是待归一的原始配置对象。
  const dto = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  return {
    cookie_id: typeof dto.cookie_id === 'string' && dto.cookie_id ? dto.cookie_id : accountID,
    enabled: dto.enabled === true,
    endpoint_url: typeof dto.endpoint_url === 'string' ? dto.endpoint_url : '',
    token_configured: dto.token_configured === true,
    request_timeout_seconds: typeof dto.request_timeout_seconds === 'number' ? dto.request_timeout_seconds : 15,
    max_session_seconds: typeof dto.max_session_seconds === 'number' ? dto.max_session_seconds : 120,
    order_context_enabled: dto.order_context_enabled === true,
    protocol: AGENT_REPLY_PROTOCOLS.find(/* candidate 是允许的回复协议。 */ candidate => candidate === dto.protocol) ?? 'v1',
    model: typeof dto.model === 'string' ? dto.model : '',
    system_prompt: typeof dto.system_prompt === 'string' ? dto.system_prompt : '',
  };
};

// agentReplyTokenBody 把表单的令牌命令转换为请求体；只有 replace 才携带令牌明文。
const agentReplyTokenBody = (payload: AgentReplyPayload) => ({ action: payload.token_action, value: payload.token_action === 'replace' ? payload.token_value : '' });

// getAgentReplySettings 读取账号的 Agent 回复配置；未保存过时服务端返回默认关闭值。
export const getAgentReplySettings = async (accountID: string, options?: RequestControlOptions, scope: 'account' | 'personal' = 'account'): Promise<AgentReplySettings> => {
  // response 保存配置读取接口的成功响应。
  const response = await runContractRequest(/* signal 控制读取取消；scope 只选择固定 API，个人接口不发送用户或账号标识。 */ signal => scope === 'personal'
    ? contractClient.GET('/api/v1/global-agent-reply', { signal })
    : contractClient.GET('/api/v1/agent-replies/{cookie_id}', { params: { path: { cookie_id: accountID } }, signal }), options) as unknown;
  return normalizeAgentReplySettings(response, accountID);
};

// saveAgentReplySettings 保存账号的 Agent 回复配置，返回服务端确认的配置（不含令牌）。
export const saveAgentReplySettings = async (accountID: string, payload: AgentReplyPayload, scope: 'account' | 'personal' = 'account'): Promise<AgentReplySettings> => {
  // body 是两个配置范围共用的通用协议，不含用户归属字段。
  const body = {
      enabled: payload.enabled,
      endpoint_url: payload.endpoint_url,
      request_timeout_seconds: payload.request_timeout_seconds,
      max_session_seconds: payload.max_session_seconds,
      order_context_enabled: payload.order_context_enabled,
      protocol: payload.protocol,
      model: payload.model,
      system_prompt: payload.system_prompt,
      token: agentReplyTokenBody(payload),
  };
  // response 保存配置写入接口返回的无令牌摘要，个人范围不发送账号标识。
  const response = await runContractRequest(/* signal 绑定共用表单保存的请求生命周期。 */ signal => scope === 'personal'
    ? contractClient.PUT('/api/v1/global-agent-reply', { body, signal })
    : contractClient.PUT('/api/v1/agent-replies/{cookie_id}', { params: { path: { cookie_id: accountID } }, body, signal })) as unknown;
  return normalizeAgentReplySettings(response, accountID);
};

// AGENT_REPLY_TEST_TIMEOUT_MS 是 Agent 测试连接的页面等待上限（毫秒），需大于可配置的最长单次请求超时 30 秒，避免页面先于服务端放弃。
const AGENT_REPLY_TEST_TIMEOUT_MS = 45_000;

// testAgentReplyConnection 用表单草稿向 Agent 发送一次 ping；retain 令牌时服务端使用已保存令牌。
export const testAgentReplyConnection = async (accountID: string, payload: AgentReplyPayload, options?: RequestControlOptions, scope: 'account' | 'personal' = 'account'): Promise<AgentReplyTestResult> => {
  // body 沿用通用 Agent 测试契约，retain 令牌所属范围由固定 API 决定。
  const body = { endpoint_url: payload.endpoint_url, request_timeout_seconds: payload.request_timeout_seconds, protocol: payload.protocol, model: payload.model, token: agentReplyTokenBody(payload) };
  // response 保存连接测试接口的诊断响应。
  const response = await runContractRequest(/* signal 控制连接测试取消，不会发送买家消息。 */ signal => scope === 'personal'
    ? contractClient.POST('/api/v1/global-agent-reply/test', { body, signal })
    : contractClient.POST('/api/v1/agent-replies/{cookie_id}/test', { params: { path: { cookie_id: accountID } }, body, signal }), { timeoutMs: AGENT_REPLY_TEST_TIMEOUT_MS, ...options }) as unknown;
  // dto 是待归一的诊断对象。
  const dto = (response && typeof response === 'object' ? response : {}) as Record<string, unknown>;
  // status 是校验后的诊断状态，未知值退回不可达。
  const status = AGENT_REPLY_TEST_STATUSES.find(/* candidate 是允许的诊断状态。 */ candidate => candidate === dto.status) ?? 'unreachable';
  return {
    status,
    status_code: typeof dto.status_code === 'number' ? dto.status_code : 0,
    duration_ms: typeof dto.duration_ms === 'number' ? dto.duration_ms : 0,
    handled: dto.handled === true,
    working: dto.working === true,
    reply_count: typeof dto.reply_count === 'number' ? dto.reply_count : 0,
  };
};

// normalizeItemGroupMembers 把服务端分组成员归一为账号-商品组合：优先 items/members 的
// {cookie_id,item_id} 记录；只有旧 item_ids 时账号记为空串。重复组合只保留一份。
const normalizeItemGroupMembers = (dto: Record<string, unknown>): ItemGroupMember[] => {
  // members 保存去重后的成员组合，顺序与服务端一致。
  const members: ItemGroupMember[] = [];
  // seen 记录已收录的账号-商品键，避免重复成员。
  const seen = new Set<string>();
  // pushMember 收录一件成员，空商品标识与重复组合直接丢弃；cookieID、itemID 是成员的账号与商品标识。
  const pushMember = (cookieID: string, itemID: string) => {
    if (!itemID) return;
    // memberKey 是成员的账号-商品键。
    const memberKey = `${cookieID}-${itemID}`;
    if (seen.has(memberKey)) return;
    seen.add(memberKey);
    members.push({ cookie_id: cookieID, item_id: itemID });
  };
  // rawMembers 是服务端返回的成员记录数组，字段名 items 与 members 都接受。
  const rawMembers = Array.isArray(dto.items) ? dto.items : Array.isArray(dto.members) ? dto.members : null;
  if (rawMembers) {
    for (const /* candidate 是服务端返回的一条成员记录候选。 */ candidate of rawMembers) {
      if (typeof candidate === 'string' || typeof candidate === 'number') {
        pushMember('', String(candidate).trim());
      } else if (candidate && typeof candidate === 'object') {
        // record 是成员记录对象，账号与商品标识字段的下划线与驼峰写法都接受。
        const record = candidate as Record<string, unknown>;
        // cookieID 是成员所属账号标识，缺失时为空串。
        const cookieID = typeof record.cookie_id === 'string' || typeof record.cookie_id === 'number' ? String(record.cookie_id).trim()
          : typeof record.cookieId === 'string' || typeof record.cookieId === 'number' ? String(record.cookieId).trim() : '';
        // itemID 是成员商品标识，缺失时为空串并被丢弃。
        const itemID = typeof record.item_id === 'string' || typeof record.item_id === 'number' ? String(record.item_id).trim()
          : typeof record.itemId === 'string' || typeof record.itemId === 'number' ? String(record.itemId).trim() : '';
        pushMember(cookieID, itemID);
      }
    }
    return members;
  }
  if (Array.isArray(dto.item_ids)) {
    for (const /* candidate 是旧形状的单个成员商品标识候选。 */ candidate of dto.item_ids) {
      if (typeof candidate === 'string' || typeof candidate === 'number') pushMember('', String(candidate).trim());
    }
  }
  return members;
};

// normalizeItemGroup 把服务端分组 DTO 归一为 UI 模型，缺失字段使用与全局 Agent 配置一致的默认值。
const normalizeItemGroup = (raw: unknown): ItemGroup => {
  // dto 是待归一的原始分组对象；写入接口可能以 data/group 包裹返回，先解开一层。
  const dto = (objectFrom<Record<string, unknown>>(raw, ['data', 'group', 'result']) || {}) as Record<string, unknown>;
  return {
    id: typeof dto.id === 'string' || typeof dto.id === 'number' ? String(dto.id) : '',
    name: typeof dto.name === 'string' ? dto.name : '',
    enabled: dto.enabled === true,
    endpoint_url: typeof dto.endpoint_url === 'string' ? dto.endpoint_url : '',
    token_configured: dto.token_configured === true,
    request_timeout_seconds: typeof dto.request_timeout_seconds === 'number' ? dto.request_timeout_seconds : 15,
    max_session_seconds: typeof dto.max_session_seconds === 'number' ? dto.max_session_seconds : 120,
    order_context_enabled: dto.order_context_enabled === true,
    protocol: AGENT_REPLY_PROTOCOLS.find(/* candidate 是允许的回复协议。 */ candidate => candidate === dto.protocol) ?? 'v1',
    model: typeof dto.model === 'string' ? dto.model : '',
    system_prompt: typeof dto.system_prompt === 'string' ? dto.system_prompt : '',
    items: normalizeItemGroupMembers(dto),
  };
};

// itemGroupWriteBody 把表单载荷转换为配置写入请求体；只有 replace 命令才携带令牌明文，其余命令 token 为空串。
// 成员不在配置请求中提交，保存配置不会触碰组内商品。
const itemGroupWriteBody = (payload: ItemGroupPayload) => ({
  name: payload.name,
  enabled: payload.enabled,
  endpoint_url: payload.endpoint_url,
  request_timeout_seconds: payload.request_timeout_seconds,
  max_session_seconds: payload.max_session_seconds,
  order_context_enabled: payload.order_context_enabled,
  protocol: payload.protocol,
  model: payload.model,
  system_prompt: payload.system_prompt,
  token_action: payload.token_action,
  token: payload.token_action === 'replace' ? payload.token_value : '',
});

// getItemGroups 读取商品分组列表；服务端直接返回数组，{groups:[...]} 等包裹形状一并兼容。
export const getItemGroups = async (options?: RequestControlOptions): Promise<ItemGroup[]> => {
  // response 保存分组列表接口的成功响应。
  const response = await runContractRequest(/* signal 控制商品分组列表读取的取消和超时。 */ signal => contractClient.GET('/api/v1/item-groups', { signal }), options) as unknown;
  return collectionFrom<unknown>(response, ['groups', 'data', 'items']).map(normalizeItemGroup);
};

// createItemGroup 新建商品分组，返回服务端确认的分组（含新分组标识）。
export const createItemGroup = async (payload: ItemGroupPayload): Promise<ItemGroup> => {
  // response 保存新建接口返回的分组摘要。
  const response = await runContractRequest(/* signal 控制商品分组创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/item-groups', { body: itemGroupWriteBody(payload), signal })) as unknown;
  return normalizeItemGroup(response);
};

// updateItemGroup 更新已有商品分组的配置，返回服务端确认的分组。
export const updateItemGroup = async (groupID: string, payload: ItemGroupPayload): Promise<ItemGroup> => {
  // response 保存更新接口返回的分组摘要。
  const response = await runContractRequest(/* signal 控制商品分组更新请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/item-groups/{group_id}', { params: { path: { group_id: groupID } }, body: itemGroupWriteBody(payload), signal })) as unknown;
  return normalizeItemGroup(response);
};

// deleteItemGroup 删除商品分组；组内商品删除后回到未分组状态，走账号全局 Agent。
export const deleteItemGroup = async (groupID: string): Promise<void> => {
  await runContractRequest(/* signal 控制商品分组删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/item-groups/{group_id}', { params: { path: { group_id: groupID } }, signal }));
};

// normalizeAuditEvent 把传输层事件转换为 UI 模型；秒级时间换算为毫秒。
const normalizeAuditEvent = (item: AutomationAuditEventTransport): AutomationAuditEvent => ({
  id: item.id,
  cookieId: item.cookie_id,
  orderId: item.order_id,
  itemId: item.item_id,
  ruleId: item.rule_id,
  runId: item.run_id,
  triggerType: item.trigger_type,
  source: item.source,
  eventType: item.event_type,
  status: item.status,
  actionType: item.action_type,
  summary: item.summary,
  reason: item.reason,
  createdAtMs: item.created_at * 1000,
});

// getAutomationAuditEvents 分页读取规则日志；调用方通过 signal 在筛选变化或卸载时取消旧请求。
export const getAutomationAuditEvents = async (query: AutomationAuditQuery, options?: RequestControlOptions): Promise<AutomationAuditPage> => {
  // response 是通过契约客户端读取的分页响应，空筛选项省略。
  const response: AutomationAuditEventListTransport = await runContractRequest(/* signal 绑定当前规则日志请求的生命周期。 */ signal => contractClient.GET('/api/v1/automation-audit-events', {
    params: {
      query: {
        cookie_id: query.cookieId || undefined,
        status: query.status || undefined,
        trigger_type: query.triggerType || undefined,
        search: query.search.trim() || undefined,
        run_id: query.runId > 0 ? query.runId : undefined,
        page: query.page,
        page_size: query.pageSize,
      },
    },
    signal,
  }), options);
  return { events: response.data.map(normalizeAuditEvent), total: response.total, totalPages: Math.max(1, response.total_pages) };
};

// getAuditOrderDeliveredCards 按需读取订单已发出的卡密正文；只在用户主动点击查看时调用，升级前的订单返回空数组。
export const getAuditOrderDeliveredCards = async (orderId: string, options?: RequestControlOptions): Promise<AuditDeliveredCard[]> => {
  // result 是订单已发卡密响应，明文只存在于本次请求结果中。
  const result = await runContractRequest(/* signal 绑定当前查看操作的生命周期。 */ signal => contractClient.GET('/api/v1/orders/{order_id}/delivered-cards', {
    params: { path: { order_id: orderId } },
    signal,
  }), options);
  return result.data.map(/* item 是一条传输层售出记录。 */ item => ({
    id: item.id,
    cardName: item.card_name,
    content: item.content,
    deliveredAtMs: (item.sold_at || item.created_at) * 1000,
  }));
};

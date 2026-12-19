import React from 'react';
import { AGENT_MODEL_MAX_LENGTH, AGENT_PROMPT_MAX_LENGTH, AGENT_REQUEST_TIMEOUT_MAX, AGENT_REQUEST_TIMEOUT_MIN, AGENT_SESSION_MAX, AGENT_SESSION_MIN, agentAddressLabel, isModelProtocol, isPlatformProtocol } from '../agentReply';
import type { AgentReplyForm } from '../agentReply';
import type { AgentReplyProtocol } from '../api';

// AGENT_PROTOCOL_GROUPS 是协议下拉框的分组选项：Agent 平台（自建 v1、Dify、FastGPT）与直连大模型（OpenAI 兼容、Anthropic）。
const AGENT_PROTOCOL_GROUPS: ReadonlyArray<{
  // label 是分组标题。
  label: string;
  // options 是该分组下的协议选项。
  options: ReadonlyArray<{
    // value 是提交给服务端的协议标识。
    value: AgentReplyProtocol;
    // label 是下拉框展示文案。
    label: string;
  }>;
}> = [
  { label: 'Agent 平台（工作流）', options: [
    { value: 'dify', label: 'Dify' },
    { value: 'fastgpt', label: 'FastGPT' },
    { value: 'v1', label: '自建 Agent（助手 v1 协议）' },
  ] },
  { label: '直连大模型（无工作流）', options: [
    { value: 'openai', label: 'OpenAI 兼容（chat/completions）' },
    { value: 'anthropic', label: 'Anthropic（Messages）' },
  ] },
];

// ENDPOINT_PLACEHOLDERS 是各协议地址输入框的占位示例，只含公开示例地址。
const ENDPOINT_PLACEHOLDERS: Record<AgentReplyProtocol, string> = {
  v1: 'https://agent.example.com/xianyu',
  openai: 'https://api.openai.com/v1',
  anthropic: 'https://api.anthropic.com',
  dify: 'https://api.dify.ai/v1 或 https://你的域名/v1',
  fastgpt: 'https://cloud.fastgpt.cn/api 或 https://你的域名/api',
};

/** AgentConfigFieldsProps 描述全局 Agent 与商品分组共用的配置字段所需的草稿和回调。 */
export interface AgentConfigFieldsProps {
  /** form 是正在编辑的 Agent 配置草稿；tokenValue 是敏感值，只存在于内存。 */
  form: AgentReplyForm;
  /** tokenConfigured 表示服务端已保存访问令牌；令牌明文永远不会回到浏览器。 */
  tokenConfigured: boolean;
  /** disabled 表示配置读取等期间字段只读。 */
  disabled?: boolean;
  /** idPrefix 是字段元素 id 前缀，保证全局表单与分组表单同页时 label 仍指向各自字段。 */
  idPrefix: string;
  /** enabledLabel 是启用开关的文案，区分全局 Agent 与分组 Agent。 */
  enabledLabel: string;
  /** tokenAriaLabel 是令牌输入框的无障碍名称，区分同页的多个令牌输入。 */
  tokenAriaLabel?: string;
  /** onUpdate 合并用户编辑的字段补丁到草稿。 */
  onUpdate: (patch: Partial<AgentReplyForm>) => void;
  /** onTokenValueChange 处理令牌输入，并由调用方决定令牌写入命令。 */
  onTokenValueChange: (value: string) => void;
  /** onBeginReplaceToken 进入“更换令牌”输入状态。 */
  onBeginReplaceToken: () => void;
  /** onMarkClearToken 标记保存时清除已保存令牌。 */
  onMarkClearToken: () => void;
  /** onKeepToken 撤销更换或清除，保留已保存令牌。 */
  onKeepToken: () => void;
}

/**
 * AgentConfigFields 渲染一套 Agent 配置字段：启用、协议、地址、模型、系统提示词、令牌、超时与订单阶段开关。
 * 组件本身无状态，草稿与令牌命令由调用方（全局配置 Hook 或商品分组 Hook）持有。
 */
const AgentConfigFields: React.FC<AgentConfigFieldsProps> = ({
  form,
  tokenConfigured,
  disabled = false,
  idPrefix,
  enabledLabel,
  tokenAriaLabel = '访问令牌',
  onUpdate,
  onTokenValueChange,
  onBeginReplaceToken,
  onMarkClearToken,
  onKeepToken,
}) => {
  // isModel 表示当前协议直接调用大模型接口（OpenAI 兼容或 Anthropic），此时地址是 Base URL、令牌是 API Key。
  const isModel = isModelProtocol(form.protocol);
  // isPlatform 表示当前协议调用 Dify / FastGPT 工作流平台，令牌是应用 API Key，会话记忆由平台维护。
  const isPlatform = isPlatformProtocol(form.protocol);

  return (
    <div className="space-y-5">
      <label className="flex items-center justify-between p-4 bg-gray-50 rounded-xl text-sm font-bold text-gray-800">
        <span>{enabledLabel}</span>
        <input type="checkbox" checked={form.enabled} disabled={disabled} onChange={/* 当前回调更新启用状态。 */ event => onUpdate({ enabled: event.target.checked })} className="w-5 h-5" />
      </label>

      <div>
        <label htmlFor={`${idPrefix}-protocol`} className="block text-sm font-bold text-gray-700 mb-2">回复协议</label>
        <select id={`${idPrefix}-protocol`} value={form.protocol} disabled={disabled} onChange={/* 当前回调切换回复协议。 */ event => onUpdate({ protocol: event.target.value as AgentReplyProtocol })} className="w-full ios-input px-4 py-3 rounded-xl">
          {AGENT_PROTOCOL_GROUPS.map(/* group 是协议分组。 */ group => (
            <optgroup key={group.label} label={group.label}>
              {group.options.map(/* option 是协议选项。 */ option => <option key={option.value} value={option.value}>{option.label}</option>)}
            </optgroup>
          ))}
        </select>
      </div>

      <div>
        <label htmlFor={`${idPrefix}-endpoint`} className="block text-sm font-bold text-gray-700 mb-2">{isModel ? '模型服务地址（Base URL）' : agentAddressLabel(form.protocol)}</label>
        <input id={`${idPrefix}-endpoint`} value={form.endpointUrl} disabled={disabled} onChange={/* 当前回调更新 Agent 地址。 */ event => onUpdate({ endpointUrl: event.target.value })} className="w-full ios-input px-4 py-3 rounded-xl" placeholder={ENDPOINT_PLACEHOLDERS[form.protocol]} autoComplete="off" />
      </div>

      {isModel && (
        <>
          <div>
            <label htmlFor={`${idPrefix}-model`} className="block text-sm font-bold text-gray-700 mb-2">模型名称{form.protocol === 'anthropic' ? '（留空使用 claude-opus-5-5）' : ''}</label>
            <input id={`${idPrefix}-model`} value={form.model} maxLength={AGENT_MODEL_MAX_LENGTH} disabled={disabled} onChange={/* 当前回调更新模型名称。 */ event => onUpdate({ model: event.target.value })} className="w-full ios-input px-4 py-3 rounded-xl" placeholder={form.protocol === 'anthropic' ? 'claude-opus-5-5' : 'gpt-4o-mini'} autoComplete="off" />
          </div>
          <div>
            <label htmlFor={`${idPrefix}-system-prompt`} className="block text-sm font-bold text-gray-700 mb-2">系统提示词（可选）</label>
            <textarea id={`${idPrefix}-system-prompt`} rows={4} value={form.systemPrompt} maxLength={AGENT_PROMPT_MAX_LENGTH} disabled={disabled} onChange={/* 当前回调更新系统提示词。 */ event => onUpdate({ systemPrompt: event.target.value })} className="w-full ios-input px-4 py-3 rounded-xl" placeholder="留空使用内置客服提示词（简短友好，不承诺价格、退款或赔偿）" />
            <p className="mt-2 text-xs text-gray-400">当前商品的 ID、标题和标价会作为参考资料自动追加到提示词；店铺规则请写进提示词。最多 {AGENT_PROMPT_MAX_LENGTH} 个字符。</p>
          </div>
        </>
      )}

      <div>
        <span className="block text-sm font-bold text-gray-700 mb-2">{isPlatform ? '应用 API Key' : isModel ? 'API Key' : '访问令牌（可选，作为 Bearer 令牌发送）'}</span>
        {form.tokenAction === 'retain' && tokenConfigured && (
          <div className="flex items-center gap-3 text-sm">
            <span className="px-3 py-2 bg-green-50 text-green-700 rounded-xl font-bold">已保存令牌（不会显示）</span>
            <button type="button" onClick={onBeginReplaceToken} className="font-bold text-blue-600 hover:underline">更换</button>
            <button type="button" onClick={onMarkClearToken} className="font-bold text-red-500 hover:underline">清除</button>
          </div>
        )}
        {form.tokenAction === 'clear' && (
          <div className="flex items-center gap-3 text-sm">
            <span className="px-3 py-2 bg-amber-50 text-amber-700 rounded-xl font-bold">保存后将清除已保存的令牌</span>
            <button type="button" onClick={onKeepToken} className="font-bold text-blue-600 hover:underline">撤销</button>
          </div>
        )}
        {(form.tokenAction === 'replace' || (form.tokenAction === 'retain' && !tokenConfigured)) && (
          <div className="flex items-center gap-3">
            <input type="password" value={form.tokenValue} onChange={/* 当前回调更新新令牌输入。 */ event => onTokenValueChange(event.target.value)} className="w-full ios-input px-4 py-3 rounded-xl" placeholder="留空表示不使用令牌" autoComplete="new-password" aria-label={tokenAriaLabel} />
            {tokenConfigured && <button type="button" onClick={onKeepToken} className="shrink-0 font-bold text-sm text-gray-600 hover:underline">取消更换</button>}
          </div>
        )}
      </div>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        <div>
          <label htmlFor={`${idPrefix}-request-timeout`} className="block text-sm font-bold text-gray-700 mb-2">单次请求超时（秒）</label>
          <input id={`${idPrefix}-request-timeout`} type="number" min={AGENT_REQUEST_TIMEOUT_MIN} max={AGENT_REQUEST_TIMEOUT_MAX} value={form.requestTimeoutSeconds} onChange={/* 当前回调更新单次请求超时。 */ event => onUpdate({ requestTimeoutSeconds: Number(event.target.value) })} className="w-full ios-input px-4 py-3 rounded-xl" />
          <p className="mt-2 text-xs text-gray-400">{AGENT_REQUEST_TIMEOUT_MIN}–{AGENT_REQUEST_TIMEOUT_MAX} 秒{isPlatform ? '（仅测试连接用）' : ''}</p>
        </div>
        <div>
          <label htmlFor={`${idPrefix}-session`} className="block text-sm font-bold text-gray-700 mb-2">单轮对话总时长上限（秒）</label>
          <input id={`${idPrefix}-session`} type="number" min={AGENT_SESSION_MIN} max={AGENT_SESSION_MAX} value={form.maxSessionSeconds} onChange={/* 当前回调更新单轮总时长。 */ event => onUpdate({ maxSessionSeconds: Number(event.target.value) })} className="w-full ios-input px-4 py-3 rounded-xl" />
          <p className="mt-2 text-xs text-gray-400">含轮询等待；{AGENT_SESSION_MIN}–{AGENT_SESSION_MAX} 秒。单轮最多请求 60 次、发送 10 条回复（其中图片 3 张）。</p>
        </div>
      </div>

      {!isPlatform && <label className="flex items-start gap-2 text-sm font-bold text-gray-700">
        <input type="checkbox" checked={form.orderContextEnabled} onChange={/* 当前回调切换订单阶段携带开关。 */ event => onUpdate({ orderContextEnabled: event.target.checked })} className="mt-1" />
        <span>请求中携带买家订单阶段<span className="block text-xs font-normal text-gray-400">仅本地记录，可能滞后，不含订单号与收货信息</span></span>
      </label>}
    </div>
  );
};

export default AgentConfigFields;

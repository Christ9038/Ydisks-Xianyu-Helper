import { AlertCircle } from 'lucide-react';
import React, { useEffect } from 'react';
import { agentAddressLabel, isModelProtocol, isPlatformProtocol, useAgentReply } from '../agentReply';
import AgentConfigFields from './AgentConfigFields';
import type { AgentReplyProtocol, AgentReplyTestResult } from '../api';
import Toast from './Toast';

// AGENT_REPLY_TOAST_MS 是操作提示的自动消失时长（毫秒）。
const AGENT_REPLY_TOAST_MS = 2500;

// AGENT_PROTOCOL_EXAMPLE 是配置页展示的协议示例，只包含占位数据，不含任何真实凭证。
const AGENT_PROTOCOL_EXAMPLE = `方向：助手向你配置的 Agent/工作流地址发起出站 POST JSON；工作流同步返回回复，不需要反向调用助手发送 API。
可选认证头：Authorization: Bearer <由你设置的令牌>。不要将闲鱼 Cookie 或助手登录凭据发送给工作流。

文字请求示例：
{"version":1,"event":"message","turn_id":"fixture-turn","sequence":1,
 "account_id":"fixture-account","chat_id":"fixture-chat","item_id":"fixture-item",
 "buyer":{"user_id":"fixture-buyer","name":"示例买家"},
 "message":{"id":"fixture-message","type":"text","text":"在吗"},
 "messages":[{"id":"fixture-message","type":"text","text":"在吗"}]}

买家图片消息使用 {"id":"fixture-image","type":"image","text":"[图片]","image_url":"https://images.example/buyer.png"}。
请求字段：version 固定 1；event 为 message/poll/ping；turn_id、sequence 关联轮次。
account_id/chat_id 是实际发送账号和会话，不是全局配置标识。item_id 可为空。
message 是兼容单条形态，messages 是按到达顺序合并的消息，应优先读取；不提供历史。
可选 item={id,title,price} 来自本地缓存，order_context={orders:[{stage,quantity,spec_name,spec_value}]} 仅开启订单阶段后携带。
replaces_turn_id 表示新消息顶替的旧任务，应丢弃旧任务，不能重复返回已经发出的回复。

同时回复文字和图片（返回 2xx JSON）：
{"handled":true,"working":false,"replies":[{"text":"在的"},{"image_url":"https://images.example/reply.png"}],"poll_after_ms":2000}
一条 reply 支持 text、image_url（至少一个非空）；两者同时存在时先发图片，再发文字。
图片必须是可下载的 http(s) 图片，助手使用原有出站限制、下载校验、实际账号上传与聊天发送链路；单图最多 10 MiB。
handled 默认为 true；false 表示未接手，可交给下一层回复。working=true 时助手继续 POST event=poll（无新 message/messages），下一次仅返回新增回复。
poll_after_ms 以毫秒计，运行时限制为 1000–10000；不填使用 2000。测试连接发送 event=ping，不携带买家消息或发送买家回复。

上限和错误：单次响应最多 256 KiB；单轮最多 60 次请求、10 条回复、3 张图片，并受配置超时限制。
非 2xx、超时、无效 JSON/字段或出站策略拒绝均视为调用失败。接手前失败可交给后续 AI/默认回复；接手后、发送失败或结果不确定只终止本轮，不重发、不重复降级。
新消息会取消尚未提交的旧轮次，人工接管和账号停止同样遵循既有取消规则。

管理 API 方向相反：浏览器通过登录会话 GET/PUT /api/v1/global-agent-reply，POST /api/v1/global-agent-reply/test；只管理当前登录者，不接受目标用户。
保存沿用 enabled、endpoint_url、protocol、model、system_prompt、request_timeout_seconds、max_session_seconds、order_context_enabled 和 token={action:retain/replace/clear,value}。
摘要只有 token_configured，不返回令牌；cookie_id 固定为空。访问令牌不能调用个人配置 API，工作流无需调用这些管理接口。`;

/** AgentReplyPanelProps 描述 Agent 回复面板需要的账号上下文。 */
interface AgentReplyPanelProps {
  /** accountID 是规则页当前选择的账号；空串表示全部账号，此时不能配置。 */
  accountID: string;
  /** personal 为真时编辑当前登录者的同一份个人配置，不依赖规则页所选账号。 */
  personal?: boolean;
}

// testResultText 把连接测试的诊断结果转换为一行用户可读文案。
// protocol 是当前协议：v1 展示 Agent 接手与轮询信息，其余协议只展示对方是否有回复。
const testResultText = (result: AgentReplyTestResult, protocol: AgentReplyProtocol): string => {
  // isModel 表示当前协议直接调用大模型接口。
  const isModel = isModelProtocol(protocol);
  // isPlatform 表示当前协议调用 Dify / FastGPT 平台。
  const isPlatform = isPlatformProtocol(protocol);
  // peer 是提示文案里对方的称呼。
  const peer = isPlatform ? agentAddressLabel(protocol).replace(' 地址', '') : isModel ? '模型服务' : 'Agent ';
  switch (result.status) {
    case 'ok':
      if (isPlatform) return `连接成功（${result.duration_ms} ms）：${peer} 已正常回复`;
      if (isModel) return `连接成功（${result.duration_ms} ms）：${result.reply_count > 0 ? '模型已正常回复' : '模型已响应但没有文字回复'}`;
      return `连接成功（${result.duration_ms} ms）：${result.handled ? '接手' : '不接手'}，${result.working ? '仍在处理' : '已完成'}，返回 ${result.reply_count} 条回复`;
    case 'http_error': return `${peer}返回了 HTTP ${result.status_code}，请检查地址、${isPlatform ? '应用 API Key' : isModel ? '密钥与模型名称' : '访问令牌'}`;
    case 'invalid_response': return isPlatform ? `${peer} 没有返回文字回复，请检查应用是否发布` : 'Agent 返回的内容不符合协议，请检查响应 JSON';
    default: return `无法连接到${peer}，请检查地址、网络和出站限制`;
  }
};

/** AgentReplyPanel 配置“把买家消息转发给自建 Agent”的账号级回复：地址、令牌、超时与连接测试。 */
const AgentReplyPanel: React.FC<AgentReplyPanelProps> = ({ accountID: selectedAccountID, personal = false }) => {
  /** accountID 是表单请求隔离键；个人范围仅作为本地状态键，不发送到后端，不代表平台账号。 */
  const accountID = personal ? 'personal' : selectedAccountID;
  // agent 汇总配置、表单草稿和异步动作；所有请求都由 Hook 负责取消与过期丢弃。
  const agent = useAgentReply(accountID, personal ? 'personal' : 'account');
  // form、settings、toast 是编辑中的草稿、服务端确认的配置与操作提示。
  const { form, settings, toast, dismissToast } = agent;

  useEffect(/* 当前副作用在出现提示后定时清除，卸载或提示变化时清理计时器。 */ () => {
    if (!toast) return;
    // timer 是提示自动消失的计时器。
    const timer = window.setTimeout(dismissToast, AGENT_REPLY_TOAST_MS);
    return /* 当前回调清理未触发的提示计时器。 */ () => window.clearTimeout(timer);
  }, [toast, dismissToast]);

  // isV1 表示当前协议是自建 Agent v1 协议。
  const isV1 = form.protocol === 'v1';
  // tokenConfigured 表示服务端已保存访问令牌；令牌明文永远不会回到浏览器。
  const tokenConfigured = settings?.token_configured === true;
  // busy 表示读取、保存或测试正在进行，期间禁用相关按钮。
  const busy = agent.loading || agent.submitting;

  return (
    <section className="bg-white rounded-xl border border-gray-100 p-6 shadow-sm space-y-5">
      <div className="flex items-start gap-2 text-sm text-blue-700 bg-blue-50 px-4 py-2 rounded-xl">
        <AlertCircle className="w-4 h-4 mt-0.5 shrink-0" />
        <span>
          {personal ? '个人全局 Agent 默认关闭，仅覆盖你有权限的账号；分组、账号 Agent 或关键词已处理时不会重复回复。' : '开启后，没有命中关键词的买家消息（文字或图片）会转发给你自己的 Agent 或大模型服务，并把回复发回给买家。'}
          优先级：商品首次回复 → 关键词 → Agent → AI → 默认回复。Agent 不接手或请求失败时，会继续走 AI 与默认回复。Agent 的回复不会触发自动改价。
          选择 Dify、FastGPT、OpenAI 兼容或 Anthropic 时，每批（合并后的）买家消息只发起一次请求（不轮询、最多回复一条文字），买家图片会随请求发送，平台不支持图片时降级为纯文字。
        </span>
      </div>

      {!accountID && <div className="text-center py-16 text-gray-400">请先在右上角选择账号</div>}
      {accountID && agent.loadError && (
        <div className="text-sm text-red-600 bg-red-50 px-4 py-2 rounded-xl flex items-center justify-between gap-3">
          <span>加载失败：{agent.loadError}</span>
          <button onClick={/* 当前回调重新读取配置。 */ () => void agent.reload()} className="font-bold underline">重试</button>
        </div>
      )}

      {accountID && !agent.loadError && (
        <div className="space-y-5">
          <AgentConfigFields
            form={form}
            tokenConfigured={tokenConfigured}
            disabled={agent.loading}
            idPrefix={personal ? 'personal-agent' : 'agent'}
            enabledLabel={personal ? '启用个人全局 Agent' : '启用 Agent 回复'}
            onUpdate={agent.updateForm}
            onTokenValueChange={agent.setTokenValue}
            onBeginReplaceToken={agent.beginReplaceToken}
            onMarkClearToken={agent.markClearToken}
            onKeepToken={agent.keepToken}
          />

          {agent.testResult && (
            <div role="status" className={`text-sm px-4 py-3 rounded-xl ${agent.testResult.status === 'ok' ? 'bg-green-50 text-green-700' : 'bg-red-50 text-red-600'}`}>{testResultText(agent.testResult, form.protocol)}</div>
          )}

          <div className="flex justify-end gap-3">
            <button onClick={/* 当前回调发起连接测试。 */ () => void agent.test()} disabled={busy || agent.testing} className="px-5 py-3 rounded-2xl font-bold bg-gray-100 hover:bg-gray-200 text-gray-700 disabled:opacity-50">{agent.testing ? '测试中…' : '测试连接'}</button>
            <button onClick={/* 当前回调保存配置。 */ () => void agent.save()} disabled={busy} className="ios-btn-primary px-6 py-3 rounded-2xl font-extrabold disabled:opacity-50">{agent.submitting ? '保存中…' : '保存'}</button>
          </div>

          {isV1 && (
            <details className="text-sm text-gray-600">
              <summary className="cursor-pointer font-bold text-gray-700">Agent 接口协议</summary>
              <pre className="mt-3 p-4 bg-gray-50 rounded-xl overflow-x-auto text-xs whitespace-pre-wrap break-all">{AGENT_PROTOCOL_EXAMPLE}</pre>
            </details>
          )}
        </div>
      )}
      <Toast toast={toast} />
    </section>
  );
};

export default AgentReplyPanel;

// models 保存本 feature adapter 输出的 UI 模型；这些模型不直接代表 HTTP DTO。
/** 确认发货携带凭证的模式：delivery 卡密/模板全文，fixed 固定文字，none 不携带。 */
export type ConsignProofMode = 'delivery' | 'fixed' | 'none';

/** 人工介入暂停范围：ai 只暂停 Agent 与 AI 回复，all 暂停全部自动回复。 */
export type ManualTakeoverScope = 'ai' | 'all';

/** 由当前 feature adapter 归一后的 AccountDetail UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountDetail {
  /** 闲鱼账号稳定标识。 */
  id: string;
  /** 账号是否已配置平台凭证；摘要接口只返回状态，不返回 Cookie 明文。 */
  cookie_configured?: boolean;
  /** 账号是否允许运行。 */
  enabled: boolean;
  /** 是否自动发货（付款后发卡密/模板消息）。 */
  auto_confirm: boolean;
  /** 自动发货后是否自动转已发货。 */
  auto_consign: boolean;
  /** 砍价“待刀成”阶段是否自动调用免拼接口。 */
  auto_bargain: boolean;
  /** 商品售出后是否自动通过网页端编辑接口重新上架；旧后端可能缺失，按关闭处理。 */
  auto_relist?: boolean;
  /** 确认发货携带凭证的模式；adapter 已归一，缺失时按 delivery 处理。 */
  consign_proof_mode?: ConsignProofMode;
  /** 固定文字模式下提交给平台的用户自填文字。 */
  consign_proof_text?: string;
  /** 人工回复买家后该会话暂停自动回复的分钟数；adapter 已归一，0 表示关闭。 */
  manual_takeover_minutes?: number;
  /** 人工介入暂停范围；adapter 已归一，缺失时按 ai 处理。 */
  manual_takeover_scope?: ManualTakeoverScope;
  /** 买家分段消息的合并等待秒数（1–10）；adapter 已归一，旧后端缺失时按 3 处理。 */
  reply_merge_seconds?: number;
  /** 用户为账号设置的备注。 */
  remark?: string;
  /** 自动回复暂停时长，单位为分钟。 */
  pause_duration?: number;
  /** 暂停结束时间的 Unix 秒。 */
  paused_until?: number;
  /** 当前是否处于暂停状态。 */
  paused?: boolean;
  // 登录信息
  /** 用于密码登录的闲鱼用户名。 */
  username?: string;
  /** 是否已保存密码登录秘密；摘要接口只返回状态，不返回密码明文。 */
  login_password_configured?: boolean;
  /** 是否在密码登录时显示浏览器。 */
  show_browser?: boolean;
  // Frontend helpers
  /** 平台账号昵称。 */
  nickname?: string;
  /** 平台账号头像地址。 */
  avatar_url?: string;
  /** 资料刷新失败时的说明。 */
  profile_error?: string;
  /** 当前账号运行状态。 */
  runtime_state?: 'starting' | 'connecting' | 'online' | 'reconnecting' | 'auth_expired' | 'verification_required' | 'runtime_conflict' | 'error' | 'stopped' | 'disabled';
  /** 当前运行状态的用户可见说明。 */
  runtime_message?: string;
  /** 当前运行实例是否已连接。 */
  runtime_connected?: boolean;
  /** 运行状态快照的更新时间。 */
  runtime_updated_at?: string;
  /** 定时续期被平台要求安全验证且尚未完成；为真时账号卡片展示“完成安全验证”入口。 */
  verification_pending?: boolean;
  // AI设置
  /** 是否启用账号 AI 回复。 */
  ai_enabled?: boolean;
  /** 是否把 AI 有效报价自动应用到待付款订单。 */
  auto_adjust_price_enabled?: boolean;
  /** 允许的最大折扣比例。 */
  max_discount_percent?: number;
  /** 允许的最大折扣金额。 */
  max_discount_amount?: number;
  /** 允许的最大砍价轮次。 */
  max_bargain_rounds?: number;
  /** 账号自定义提示词。 */
  custom_prompts?: string;
	// 账号级计划任务
	/** 是否启用自动评价。 */
	auto_rate_enabled?: boolean;
	/** 自动评价使用的文案。 */
	rate_content?: string;
	/** 是否启用每日擦亮。 */
	auto_polish_enabled?: boolean;
	/** 每日擦亮执行时间。 */
	polish_time?: string;
	/** 是否在买家确认收货后自动求小红花。 */
	auto_flower_enabled?: boolean;
	/** 最近一次自动评价扫描时间。 */
	last_rate_scan_at?: number;
	/** 最近一次擦亮日期。 */
	last_polish_date?: string;
	/** 最近一次擦亮时间。 */
	last_polish_at?: number;
}

/** 由当前 feature adapter 归一后的 AccountTaskSettings UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountTaskSettings {
	/** 账号稳定标识。 */
	account_id: string;
	/** 是否启用自动评价。 */
	auto_rate_enabled: boolean;
	/** 自动评价文案。 */
	rate_content: string;
	/** 是否启用每日擦亮。 */
	auto_polish_enabled: boolean;
	/** 每日擦亮执行时间。 */
	polish_time: string;
	/** 是否在买家确认收货后自动求小红花（每单一次）。 */
	auto_flower_enabled: boolean;
	/** 最近一次自动评价扫描时间。 */
	last_rate_scan_at?: number;
	/** 最近一次擦亮日期。 */
	last_polish_date?: string;
	/** 最近一次擦亮时间。 */
	last_polish_at?: number;
}

/** 由当前 feature adapter 归一后的 AccountTaskSummary UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountTaskSummary {
	/** 任务类型。 */
	task_type: 'auto_rate' | 'auto_polish' | 'auto_flower';
	/** 发现的任务数量。 */
	found: number;
	/** 成功处理的任务数量。 */
	success: number;
	/** 处理失败的任务数量。 */
	failed: number;
	/** 跳过的任务数量。 */
	skipped: number;
	/** 批量处理结果说明。 */
	message?: string;
	/** 任务仍在后台执行，统计尚不是最终结果。 */
	in_progress?: boolean;
}

/** 由当前 feature adapter 归一后的 AIReplySettings UI 模型；不直接暴露 HTTP DTO。 */
export interface AIReplySettings {
  /** 是否启用账号 AI 回复。 */
  ai_enabled: boolean;
  /** 是否自动执行 AI 报价对应的真实订单改价。 */
  auto_adjust_price_enabled: boolean;
  /** 最大折扣比例。 */
  max_discount_percent: number;
  /** 最大折扣金额。 */
  max_discount_amount?: number;
  /** 最大砍价轮次。 */
  max_bargain_rounds: number;
  /** 自定义提示词。 */
  custom_prompts: string;
  /** AI 工作模式。 */
  ai_mode: 'bargain_only' | 'full_service';
  /** 是否向 AI 提供买家在当前商品下的本地订单阶段；默认关闭。 */
  order_context_enabled: boolean;
  /** AI 判断需要人工时是否通知人工客服并暂停 AI；默认关闭。 */
  handoff_enabled: boolean;
}

/** 由当前 feature adapter 归一后的 NotificationChannelType UI 模型；不直接暴露 HTTP DTO。 */
export type NotificationChannelType = 'dingtalk' | 'feishu' | 'feishu_app' | 'bark' | 'webhook' | 'wechat' | 'telegram' | 'email' | 'agent_event';

/** notificationChannelTypeLabel 把账号编辑页的通知渠道类型转换为用户可读名称；未知类型保持原值便于诊断。 */
export const notificationChannelTypeLabel = (type: NotificationChannelType | string): string => {
  switch (type) {
    case 'dingtalk': return '钉钉机器人';
    case 'feishu': return '飞书群机器人';
    case 'feishu_app': return '飞书机器人（扫码）';
    case 'bark': return 'Bark';
    case 'webhook': return '自定义 Webhook';
    case 'wechat': return '企业微信机器人';
    case 'telegram': return 'Telegram';
    case 'email': return '邮件';
    case 'agent_event': return 'Agent 事件';
    default: return String(type);
  }
};
/** 由当前 feature adapter 归一后的 NotificationEventType UI 模型；不直接暴露 HTTP DTO。 */
export type NotificationEventType =
  | 'account_offline'
  | 'account_recovered'
  | 'account_disabled'
  | 'security_verification'
  | 'token_renewal'
  | 'delivery_result'
  | 'manual_intervention_required'
  | 'order_refund'
  | 'chat_manual_requested'
  | 'chat_message_received'
  | 'chat_unanswered'
  | 'publish_batch_finished'
  | 'system_error';

/** 由当前 feature adapter 归一后的 NotificationChannel UI 模型；不直接暴露 HTTP DTO。 */
export interface NotificationChannel {
  /** 通知渠道标识。 */
  id: string;
  /** 通知渠道名称。 */
  name: string;
  /** 通知渠道类型。 */
  type: NotificationChannelType;
  /** 通知渠道配置。 */
  config: Record<string, unknown>;
  /** 渠道绑定的事件类型。 */
  event_types?: NotificationEventType[];
  /** 通知渠道是否启用。 */
  enabled: boolean;
  /** 创建时间。 */
  created_at?: string;
  /** 更新时间。 */
  updated_at?: string;
}

/** 账号编辑器读取的通知渠道传输结果，仅用于适配为 NotificationChannel UI 模型。 */
export interface NotificationChannelResponse {
  /** 通知渠道数值标识。 */ id: number;
  /** 用户可见渠道名称。 */ name: string;
  /** 服务端保存的渠道类型。 */ type: string;
  /** 兼容 JSON 文本的事件订阅列表。 */ event_types?: string;
  /** 渠道是否参与投递。 */ enabled: boolean;
}

/** 账号列表接口返回的非敏感具名 DTO。 */
/** 由当前 feature adapter 归一后的 AccountSummaryResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountSummaryResponse {
  /** 闲鱼账号稳定标识。 */
  id: string;
  /** 数据库中是否存在账号记录。 */
  has_cookie: boolean;
  /** 账号是否允许运行。 */
  enabled: boolean;
  /** 是否自动确认订单。 */
  auto_confirm: boolean;
  /** 自动发货后是否自动转已发货。 */
  auto_consign: boolean;
  /** 砍价“待刀成”阶段是否自动调用免拼接口。 */
  auto_bargain: boolean;
  /** 商品售出后是否自动通过网页端编辑接口重新上架；旧后端可能缺失，按关闭处理。 */
  auto_relist?: boolean;
  /** 确认发货凭证模式；旧后端可能缺失。 */
  consign_proof_mode?: string;
  /** 固定文字模式的凭证文本；旧后端可能缺失。 */
  consign_proof_text?: string;
  /** 人工介入暂停分钟数；旧后端可能缺失。 */
  manual_takeover_minutes?: number;
  /** 人工介入暂停范围；旧后端可能缺失。 */
  manual_takeover_scope?: string;
  /** 合并等待秒数；旧后端可能缺失。 */
  reply_merge_seconds?: number;
  /** 账号备注。 */
  remark: string;
  /** 自动回复暂停时长，单位为分钟。 */
  pause_duration: number;
  /** 暂停结束 Unix 秒。 */
  paused_until: number;
  /** 当前是否仍处于暂停状态。 */
  paused: boolean;
  /** 密码登录用户名。 */
  username: string;
  /** 是否允许密码登录显示浏览器；兼容旧服务端的 0/1 字符串值。 */
  show_browser: boolean | number | string;
  /** 平台昵称缓存。 */
  nickname: string;
  /** 平台头像地址。 */
  avatar_url: string;
  /** 最近一次成功登录方式。 */
  login_method: string;
  /** 最近一次成功登录时间。 */
  last_login_at: number;
  /** 资料刷新错误说明。 */
  profile_error: string;
  /** 账号级 AI 回复开关。 */
  ai_enabled: boolean;
  /** 自动评价计划开关。 */
  auto_rate_enabled: boolean;
  /** 自动评价文案。 */
  rate_content: string;
  /** 自动擦亮计划开关。 */
  auto_polish_enabled: boolean;
  /** 自动擦亮本地时间。 */
  polish_time: string;
  /** 买家确认收货后自动求小红花的开关。 */
  auto_flower_enabled: boolean;
  /** 最近一次自动评价扫描时间。 */
  last_rate_scan_at: number;
  /** 最近一次自动擦亮日期。 */
  last_polish_date: string;
  /** 最近一次自动擦亮时间。 */
  last_polish_at: number;
}

/** 账号设置变更接口的具名成功响应。 */
/** 由当前 feature adapter 归一后的 CookieSettingsResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface CookieSettingsResponse {
  /** 表示设置是否保存成功。 */
  success: boolean;
  /** 暂停结束 Unix 秒。 */
  paused_until: number;
  /** 表示账号当前是否暂停。 */
  paused: boolean;
}

/** 账号资料刷新接口的具名响应。 */
/** 由当前 feature adapter 归一后的 CookieProfileResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface CookieProfileResponse {
  /** 表示资料刷新是否成功。 */
  success: boolean;
  /** 账号稳定标识。 */
  id: string;
  /** 平台账号昵称。 */
  nickname: string;
  /** 平台账号头像地址。 */
  avatar_url: string;
  /** 资料刷新错误说明。 */
  profile_error: string;
}

/** 账号暂停时长查询接口的具名响应。 */
/** 由当前 feature adapter 归一后的 PauseDurationResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface PauseDurationResponse {
  /** 暂停时长，单位为分钟。 */
  pause_duration: number;
  /** 暂停结束 Unix 秒。 */
  paused_until: number;
  /** 表示账号当前是否暂停。 */
  paused: boolean;
}

/** 账号 AI 回复设置接口的具名响应。 */
/** 由当前 feature adapter 归一后的 AIReplySettingsResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface AIReplySettingsResponse {
  /** 账号稳定标识；默认配置响应可能省略。 */
  cookie_id?: string;
  /** AI 回复是否启用。 */
  ai_enabled: boolean;
  /** 有效 AI 报价是否会自动触发真实订单改价。 */
  auto_adjust_price_enabled: boolean;
  /** 最大折扣比例。 */
  max_discount_percent: number;
  /** 最大折扣金额。 */
  max_discount_amount: number;
  /** 最大砍价轮次。 */
  max_bargain_rounds: number;
  /** 自定义提示词。 */
  custom_prompts: string;
  /** AI 工作模式。 */
  ai_mode: 'bargain_only' | 'full_service';
  /** 是否向 AI 提供买家在当前商品下的本地订单阶段；默认关闭。 */
  order_context_enabled: boolean;
  /** AI 判断需要人工时是否通知人工客服并暂停 AI；默认关闭。 */
  handoff_enabled: boolean;
}

/** 通知绑定列表中的单条记录。 */
/** 由当前 feature adapter 归一后的 NotificationBinding UI 模型；不直接暴露 HTTP DTO。 */
export interface NotificationBinding {
  /** 账号稳定标识，列表归一化后补充。 */
  cookie_id?: string;
  /** 绑定记录主键。 */
  id?: number;
  /** 通知渠道主键。 */
  channel_id: number;
  /** 通知渠道名称。 */
  channel_name: string;
  /** 绑定是否启用。 */
  enabled: boolean;
}

/** 账号通知渠道绑定查询响应。 */
/** 由当前 feature adapter 归一后的 AccountBindingsResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountBindingsResponse {
  /** 账号稳定标识。 */
  cookie_id: string;
  /** 已绑定通知渠道主键列表。 */
  channel_ids: number[];
}

/** 简单资源创建接口的数值主键响应。 */
/** 由当前 feature adapter 归一后的 MutationIDResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface MutationIDResponse {
  /** 资源创建是否完成。 */
  success: boolean;
  /** 新资源数值主键。 */
  id: number;
}

/** 简单变更接口的统一成功响应。 */
/** 由当前 feature adapter 归一后的 OperationResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface OperationResponse {
  /** 操作是否完成。 */
  success: boolean;
  /** 可选的操作说明。 */
  message?: string;
  /** 操作完成后是否需要重新登录。 */
  requires_relogin?: boolean;
}

/** 账号任务设置响应。 */
/** 由当前 feature adapter 归一后的 AccountTaskSettingsResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountTaskSettingsResponse {
  /** 账号稳定标识。 */
  account_id: string;
  /** 是否启用自动评价。 */
  auto_rate_enabled: boolean;
  /** 自动评价文案。 */
  rate_content: string;
  /** 是否启用自动擦亮。 */
  auto_polish_enabled: boolean;
  /** 自动擦亮本地时间。 */
  polish_time: string;
  /** 买家确认收货后自动求小红花的开关。 */
  auto_flower_enabled: boolean;
  /** 最近一次评价扫描时间。 */
  last_rate_scan_at: number;
  /** 最近一次擦亮日期。 */
  last_polish_date: string;
  /** 最近一次擦亮时间。 */
  last_polish_at: number;
}

/** 账号任务执行记录响应。 */
/** 由当前 feature adapter 归一后的 AccountTaskRunResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountTaskRunResponse {
  /** 任务执行记录主键。 */
  id: number;
  /** 任务幂等键。 */
  run_key: string;
  /** 账号稳定标识。 */
  account_id: string;
  /** 任务类型。 */
  task_type: string;
  /** 任务目标标识。 */
  target_id: string;
  /** 任务业务日期。 */
  run_date: string;
  /** 任务执行状态。 */
  status: string;
  /** 本次运行发现的目标总数；旧服务端不返回。 */
  total_count?: number;
  /** 任务成功数量。 */
  success_count: number;
  /** 任务失败数量。 */
  failed_count: number;
  /** 任务失败说明。 */
  error_message: string;
  /** 下一次重试时间。 */
  next_retry_at: number;
  /** 任务开始时间。 */
  started_at: number;
  /** 任务完成时间。 */
  finished_at: number;
}

/** 账号任务执行记录列表响应。 */
/** 由当前 feature adapter 归一后的 AccountTaskRunsResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountTaskRunsResponse {
  /** 当前账号的任务执行记录。 */
  runs: AccountTaskRunResponse[];
  /** 各类任务最近一次手动执行的状态，服务重启后清空。 */
  manual_tasks: AccountManualTaskResponse[];
}

/** 一类账号任务最近一次手动执行的状态。 */
export interface AccountManualTaskResponse {
  /** 执行统计，in_progress 为 true 时尚未结束。 */
  summary: AccountTaskSummary;
  /** 执行失败原因，成功或执行中为空。 */
  error: string;
}

/** 手动执行账号任务的统计响应。 */
/** 由当前 feature adapter 归一后的 AccountTaskSummaryResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountTaskSummaryResponse extends AccountTaskSummary {
  /** 任务结果说明。 */
  message?: string;
}

/** 手动执行账号任务的成功响应。 */
/** 由当前 feature adapter 归一后的 AccountTaskRunResponseEnvelope UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountTaskRunResponseEnvelope {
  /** 任务请求是否成功完成。 */
  success: boolean;
  /** 账号任务执行统计。 */
  summary: AccountTaskSummaryResponse;
}

/** 扫码登录二维码生成响应。 */
/** 由当前 feature adapter 归一后的 QRLoginGenerateResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface QRLoginGenerateResponse {
  /** 二维码是否生成成功。 */
  success: boolean;
  /** 扫码登录会话标识。 */
  session_id: string;
  /** 二维码图片地址。 */
  qr_code_url: string;
  /** 可选的提示文本。 */
  message?: string;
}

/** 续期安全验证会话创建响应；会话沿用二维码登录的状态轮询与完成接口。 */
/** 由当前 feature adapter 归一后的 CredentialVerificationResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface CredentialVerificationResponse {
  /** 验证会话是否已创建。 */
  success: boolean;
  /** 验证会话标识，交给二维码状态轮询继续使用。 */
  session_id: string;
}

/** 二维码登录状态响应。 */
/** 由当前 feature adapter 归一后的 QRLoginStatusResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface QRLoginStatusResponse {
  /** 当前二维码会话状态。 */
  status: string;
  /** 风控验证页面截图地址，在人脸二维码不可用时作为展示兜底。 */
  verification_screenshot?: string;
  /** 闲鱼人脸风控验证二维码地址，验证页面优先展示。 */
  face_qr_url?: string;
  /** 扫码登录会话标识。 */
  session_id?: string;
	/** 持久化后的本地账号标识。 */
  account_id?: string;
  /** 是否新建了本地账号。 */
  is_new_account?: boolean;
  /** 状态提示文本。 */
  message?: string;
  /** 兼容上游可能扩展的非敏感状态字段。 */
  [key: string]: unknown;
}

/** 二维码验证完成响应。 */
/** 由当前 feature adapter 归一后的 QRLoginVerificationResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface QRLoginVerificationResponse {
  /** 验证结果是否成功。 */
  success: boolean;
  /** 平台账号标识。 */
  unb?: string;
  /** 持久化后的本地账号标识。 */
  account_id?: string;
  /** 是否新建了本地账号。 */
  is_new_account?: boolean;
}

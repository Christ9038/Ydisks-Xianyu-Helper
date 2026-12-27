// models 保存本 feature adapter 输出的 UI 模型；这些模型不直接代表 HTTP DTO。
/** 由当前 feature adapter 归一后的 SystemSettings UI 模型；不直接暴露 HTTP DTO。 */
export interface SystemSettings {
  /** 默认 AI 模型名称。 */
  ai_model?: string;
  /** 全局 AI API 密钥。 */
  ai_api_key?: string;
  /** 全局 AI API 密钥是否已在服务端配置。 */
  ai_api_key_configured?: boolean;
  /** 全局 AI API 地址。 */
  ai_api_url?: string;
  /** 全局 AI 基础地址。 */
  ai_base_url?: string;
  /** 系统默认回复文案。 */
  default_reply?: string;
  /** 是否允许注册新用户。 */
  registration_enabled?: boolean;
  /** 系统 SMTP 服务器地址。 */
  smtp_server?: string;
  /** 系统 SMTP 密码是否已在服务端配置。 */
  smtp_password_configured?: boolean;
  /** 服务端日志级别。 */
  log_level?: 'debug' | 'info' | 'warn' | 'error' | string;
  /** 服务端日志格式。 */
  log_format?: 'text' | 'json' | string;
  /** 续期日志保留天数。 */
  renewal_log_retention_days?: number;
  /** 远程验证码服务地址。 */
  'captcha.remote_service_url'?: string;
  /** 远程验证码服务密钥。 */
  'captcha.remote_secret_key'?: string;
  /** 远程验证码服务密钥是否已在服务端配置。 */
  'captcha.remote_secret_key_configured'?: boolean;
  /** 远程验证码服务 Cookie 配置。 */
  'captcha.remote_pass_cookies'?: boolean | string;
  /** 兼容未来配置键的扩展字段。 */
  /** 未知设置键只能承载服务端声明的标量值，敏感值不进入该 UI 模型。 */
  [key: string]: string | number | boolean | undefined;
}

/** 由当前 feature adapter 归一后的 NotificationChannelType UI 模型；不直接暴露 HTTP DTO。 */
export type NotificationChannelType = 'dingtalk' | 'feishu' | 'feishu_app' | 'bark' | 'webhook' | 'wechat' | 'telegram' | 'email' | 'agent_event';
/** 由当前 feature adapter 归一后的 NotificationEventType UI 模型；不直接暴露 HTTP DTO。 */
export type NotificationEventType =
  | 'account_offline'
  | 'account_recovered'
  | 'account_disabled'
  | 'security_verification'
  | 'token_renewal'
  | 'delivery_result'
  | 'automation_order_created'
  | 'automation_order_paid'
  | 'automation_buyer_reviewed'
  | 'automation_review_missing_timeout'
  | 'manual_delivery_result'
  | 'manual_intervention_required'
  | 'order_refund'
  | 'chat_manual_requested'
  | 'chat_message_received'
  | 'chat_unanswered'
  | 'publish_batch_finished'
  | 'violation_detected'
  | 'system_error';

/** FeishuAppBindingStartResult 是开始飞书扫码绑定时返回的 UI 模型；二维码地址由后端直接生成。 */
export interface FeishuAppBindingStartResult {
  /** 绑定会话标识，用于后续轮询扫码状态。 */
  session_id: string;
  /** 可直接展示的飞书扫码绑定二维码 PNG data URL。 */
  qr_code_url: string;
  /** 二维码剩余有效秒数。 */
  expires_in: number;
}

/** FeishuAppBindingStatusResult 是飞书扫码绑定轮询返回的阶段结果。 */
export interface FeishuAppBindingStatusResult {
  /** 绑定流程当前阶段；success 表示渠道已经创建或更新完成。 */
  status: 'waiting' | 'success' | 'expired' | 'error';
  /** 当前阶段的用户可读说明，后端可省略。 */
  message?: string;
  /** 绑定成功时创建或更新的通知渠道主键。 */
  channel_id?: number;
}

/** automationNotificationEventTypes 是四类自动化任务使用的独立通知开关编码。 */
export const automationNotificationEventTypes: NotificationEventType[] = [
  'automation_order_created',
  'automation_order_paid',
  'automation_buyer_reviewed',
  'automation_review_missing_timeout',
];

/** normalizeNotificationEventTypes 把旧版统一交易开关展开为可编辑的细分类别。 */
export const normalizeNotificationEventTypes = (events: NotificationEventType[]): NotificationEventType[] => {
  if (!events.includes('delivery_result')) return events;
  // normalizedEvents 保存展开旧版统一开关后的去重事件集合，保留人工发货通知的历史接收语义。
  const normalizedEvents = events.filter(
    // event 是当前事件集合中的编码；旧版统一交易编码需要替换成细分集合。
    event => event !== 'delivery_result',
  );
  return Array.from(new Set([...normalizedEvents, ...automationNotificationEventTypes, 'manual_delivery_result', 'manual_intervention_required', 'order_refund']));
};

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

/** NotificationAccountOption 是渠道弹窗中可勾选绑定的账号选项，仅含标识和展示名，不含任何凭证。 */
export interface NotificationAccountOption {
  /** id 是账号稳定标识，提交绑定时使用。 */
  id: string;
  /** label 是供用户识别账号的展示名称。 */
  label: string;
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

/** 通知渠道接口返回的原始具名 DTO。 */
/** 由当前 feature adapter 归一后的 NotificationChannelResponse UI 模型；不直接暴露 HTTP DTO。 */
export interface NotificationChannelResponse {
  /** 通知渠道主键。 */
  id: number;
  /** 通知渠道名称。 */
  name: string;
  /** 通知渠道类型。 */
  type: string;
	/** 订阅事件类型 JSON 或兼容文本。 */
	event_types?: string;
  /** 通知渠道是否启用。 */
  enabled: boolean;
  /** 所属用户主键。 */
  user_id?: number;
}

/** 通知渠道编辑接口返回的脱敏 DTO；不包含任何渠道凭据。 */
export interface NotificationChannelEditorResponse {
  /** 通知渠道主键。 */
  id: number;
  /** 通知渠道名称。 */
  name: string;
  /** 通知渠道类型。 */
  type: string;
  /** 订阅事件类型 JSON 或兼容文本。 */
  event_types?: string;
  /** 通知渠道是否启用。 */
  enabled: boolean;
  /** 邮件渠道的收件邮箱。 */
  to_email?: string;
  /** 邮件渠道是否使用独立 SMTP。 */
  use_custom_smtp?: boolean;
}

// models 保存本 feature adapter 输出的 UI 模型；这些模型不直接代表 HTTP DTO。
/** 由当前 feature adapter 归一后的 AccountDetail UI 模型；不直接暴露 HTTP DTO。 */
export interface AccountDetail {
  /** 闲鱼账号稳定标识。 */
  id: string;
  /** 账号是否已配置平台凭证；摘要接口只返回状态，不返回 Cookie 明文。 */
  cookie_configured?: boolean;
  /** 账号是否允许运行。 */
  enabled: boolean;
  /** 是否自动确认订单。 */
  auto_confirm: boolean;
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
  // AI设置
  /** 是否启用账号 AI 回复。 */
  ai_enabled?: boolean;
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
	/** 最近一次自动评价扫描时间。 */
	last_rate_scan_at?: number;
	/** 最近一次擦亮日期。 */
	last_polish_date?: string;
	/** 最近一次擦亮时间。 */
	last_polish_at?: number;
}

/** 由当前 feature adapter 归一后的 ChatSession UI 模型；不直接暴露 HTTP DTO。 */
export interface ChatSession {
	/** 仅本地列表及切换操作提供的服务器人工门禁快照；缺失代表不可操作。 */
	handoff?: ConversationHandoff;
	/** 账号稳定标识。 */
	account_id: string;
	/** 会话稳定标识。 */
	chat_id: string;
	/** 当前账号之外的会话对端平台标识。 */
	peer_user_id: string;
	/** 会话对端昵称。 */
	peer_name: string;
	/** 会话对端头像地址。 */
	peer_avatar_url?: string;
	/** 当前账号在角色商品中的身份；旧会话尚未识别时为 unknown。 */
	account_role?: 'seller' | 'buyer' | 'unknown';
	/** 已确认的买家平台标识。 */
	buyer_user_id?: string;
	/** 已确认的卖家平台标识。 */
	seller_user_id?: string;
	/** 角色结论绑定的商品标识。 */
	role_item_id?: string;
	/** 角色结论的非敏感证据来源。 */
	role_source?: string;
	/** 会话关联商品标识。 */
	item_id?: string;
	/** 会话关联商品标题。 */
	item_title?: string;
	/** 会话关联商品主图的公开地址。 */
	item_image_url?: string;
	/** 最近一条消息内容。 */
	last_message: string;
	/** 最近一条消息的 Unix 秒时间戳。 */
	last_message_at: number;
	/** 未读消息数量。 */
	unread_count: number;
}

/** 会话人工门禁；未暂停不等于已启用 Agent，不替代账号连接及规则状态。 */
export interface ConversationHandoff {
  /** 是否人工暂停。 */ paused: boolean;
  /** 是否由显式动作暂停全部回复。 */ explicit: boolean;
  /** Unix 秒截止，0 表示手动恢复或未暂停。 */ resume_at: number;
  /** 原样回传的进程内版本。 */ version: string;
  /** 生效范围。 */ scope: string;
}

/** 由当前 feature adapter 归一后的 ChatMessage UI 模型；不直接暴露 HTTP DTO。 */
export interface ChatMessage {
	/** 消息数据库主键。 */
	id: number;
	/** 消息所属账号标识。 */
	account_id: string;
	/** 消息所属会话标识。 */
	chat_id: string;
	/** 平台消息去重键。 */
	message_key: string;
	/** 消息方向。 */
	direction: 'incoming' | 'outgoing';
	/** 发送者平台标识。 */
	sender_id: string;
	/** 发送者名称。 */
	sender_name: string;
	/** 消息类型；item 表示规范 JSON 商品卡片，system 表示平台通知或交易卡片。 */
	message_type: 'text' | 'image' | 'video' | 'audio' | 'item' | 'system';
	/** 消息正文或媒体地址。 */
	content: string;
	/** 语音消息的秒级时长；非语音或平台未提供时省略。 */
	media_duration?: number;
	/** 消息发送状态。 */
	status: 'received' | 'sending' | 'sent' | 'failed' | 'uncertain';
	/** 平台已读状态；旧消息可能没有该字段。 */
	read_status?: number;
	/** 平台确认已读的 Unix 秒时间戳；未确认时省略。 */
	read_at?: number;
	/** 消息发送时间的 Unix 毫秒时间戳；历史旧数据可能是秒。 */
	sent_at: number;
}

/** 由 chat feature adapter 归一化的个人会话商品快照。 */
export interface ChatItem {
	/** 闲鱼商品稳定标识。 */
	item_id: string;
	/** 商品标题。 */
	title: string;
	/** 商品主图的 HTTP(S) 地址。 */
	image_url: string;
	/** 不含货币符号的平台价格文本。 */
	price: string;
	/** 只用于选择列表的可选商品摘要。 */
	description?: string;
}

/** 聊天商品分页的 feature UI 模型。 */
export interface ChatItemPage {
	/** 当前页商品。 */
	items: ChatItem[];
	/** 从 1 开始的当前页码。 */
	page: number;
	/** 是否还有下一页。 */
	has_more: boolean;
}

/** 由当前 feature adapter 归一后的账号级快捷回复 UI 模型；不直接暴露 HTTP DTO。 */
export interface ChatQuickReply {
  /** 快捷回复稳定标识，用于 React 列表和删除请求。 */
  id: number;
  /** 快捷回复所属的闲鱼账号标识。 */
  account_id: string;
  /** 用户点击发送时提交到当前会话的文本模板；图片快捷回复为空串。 */
  content: string;
  /** 图片快捷回复引用的图片库图片主键；0 表示文字快捷回复。 */
  library_image_id: number;
  /** 快捷回复创建的 Unix 秒时间戳。 */
  created_at: number;
}

/** 由当前 feature adapter 归一后的买家备注 UI 模型；备注按账号与买家 ID 隔离。 */
export interface ChatBuyerNote {
  /** 备注所属的闲鱼账号标识。 */
  account_id: string;
  /** 备注所属的稳定平台买家标识。 */
  buyer_id: string;
  /** 完整备注正文；空字符串表示尚未填写。 */
  content: string;
  /** 最近保存的 Unix 秒时间戳；空备注保持零值。 */
  updated_at: number;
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

/** 会话关联商品的本地信息；price 是商品标价，与订单实付分开展示。 */
export interface ConversationItem {
  /** 平台商品标识。 */ item_id: string;
  /** 商品标题，未同步时为空。 */ title: string;
  /** 商品主图地址，未同步时为空。 */ image: string;
  /** 商品标价文本，未同步时为空。 */ price: string;
}

/** 一次 API 卡退款回调结论；failed 只表示无法判断，绝不代表可以退款。 */
export interface RefundCheckResult {
  /** 回调所属 API 卡密组。 */ card_id: number;
  /** 触发回调的退款卡片平台消息 ID，与聊天消息的 message_key 相同；为空表示卡片没有可用 ID。 */ event_key: string;
  /** 回调状态。 */ status: 'pending' | 'refundable' | 'not_refundable' | 'failed';
  /** 退款 API 返回、回复买家的文案。 */ message: string;
  /** 回复买家的发送状态，空字符串表示无需回复。 */ message_status: '' | 'sent' | 'failed';
  /** 远端 HTTP 状态码，网络失败为 0。 */ http_status: number;
  /** 固定失败类别。 */ error_reason: string;
  /** 已执行回调次数。 */ attempts: number;
  /** 最近更新的 Unix 秒。 */ updated_at: number;
}

/** 聊天页展示的一笔订单；空字符串表示本地未同步，界面显示“待同步”或“未知”。 */
export interface ConversationOrder {
  /** 平台订单号。 */ order_id: string;
  /** 订单与当前会话的关联方式。 */ match: 'chat' | 'item' | 'buyer';
  /** 归一化订单状态。 */ order_status: string;
  /** 实付金额文本。 */ amount: string;
  /** 购买份数文本，缺失时不默认为 1。 */ quantity: string;
  /** 规格名称。 */ spec_name: string;
  /** 规格值。 */ spec_value: string;
  /** 订单商品标识。 */ item_id: string;
  /** 订单商品标题。 */ item_title: string;
  /** 订单商品主图。 */ item_image: string;
  /** 订单商品标价。 */ item_price: string;
  /** 订单记录的会话标识。 */ chat_id: string;
  /** 下单时间。 */ created_at: string;
  /** 付款时间。 */ paid_at: string;
  /** 发货时间。 */ shipped_at: string;
  /** 收货人。 */ receiver_name: string;
  /** 收货手机号，界面默认收起。 */ receiver_phone: string;
  /** 收货地址，界面默认收起。 */ receiver_address: string;
  /** 收货城市。 */ receiver_city: string;
  /** 是否经 API 卡发货。 */ api_delivered: boolean;
  /** 发货 API 卡是否启用了退款 API。 */ refund_api_configured: boolean;
  /** 以 API 方式发货的卡密组数量。 */ api_card_groups: number;
  /** 其中启用了退款 API 的卡密组数量。 */ refund_configured_groups: number;
  /** 退款 API 回调结论。 */ refund_checks: RefundCheckResult[];
}

/** 会话订单查询结果。 */
export interface ConversationOrders {
  /** 会话关联商品，未同步时为空。 */ item?: ConversationItem;
  /** 按会话关联优先排列的订单。 */ orders: ConversationOrder[];
}

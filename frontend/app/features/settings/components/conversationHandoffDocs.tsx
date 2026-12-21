/** 产品内入站管理 API 文档，复用外部 API 管理入口，不替换 Agent 工作流协议说明。 */
export const ConversationHandoffDocs = () => <details className="rounded-2xl border border-slate-200 bg-white p-5">
  <summary className="cursor-pointer font-bold text-slate-900">会话接管 API 文档</summary>
  <div className="mt-4 space-y-4 text-sm leading-6 text-slate-600">
    <p>这是外部系统调用本产品的管理 API。Agent 工作流请求与回复协议仍在规则的 Agent 配置说明中，方向与此不同。</p>
    <p>鉴权沿用登录会话或 Authorization: Bearer &lt;你的访问令牌&gt;。查询需要 chat:read，两个切换动作需要 chat:takeover；只能操作令牌属主的账号和该账号下可见会话。account_id 与 chat_id 共同确定身份，不得以列表筛选值替代真实账号。</p>
    <h3 className="font-bold text-slate-800">查询当前会话状态</h3>
    <pre className="overflow-x-auto rounded-lg bg-slate-50 p-3 text-xs">{'GET /api/v1/chat/sessions?account_id=example-account\n\n{"sessions":[{"account_id":"example-account","chat_id":"example-chat","peer_user_id":"example-peer","peer_name":"示例用户","last_message":"","last_message_at":0,"unread_count":0,"handoff":{"paused":true,"explicit":true,"resume_at":0,"version":"example-version","scope":"all"}}],"has_more":false,"platform_has_more":false,"stored_has_more":false}'}</pre>
    <p>handoff 来自同一个账号运行时 tracker，仅附加到现有本地会话分页，不扩大分页；不要传 refresh=1 来刷新接管状态。handoff 缺失表示运行时不可用。paused=false 只表示没有人工门禁，不保证 Agent 已启用、已配置或会回复；账号离线、安全暂停和原回复优先级仍生效。</p>
    <h3 className="font-bold text-slate-800">转人工与交回 AI</h3>
    <pre className="overflow-x-auto rounded-lg bg-slate-50 p-3 text-xs">{'PUT /api/v1/chat/sessions/handoff\nContent-Type: application/json\n\n{"account_id":"example-account","chat_id":"example-chat","mode":"human","version":"从查询原样取得"}\n\n{"session":{"account_id":"example-account","chat_id":"example-chat","peer_user_id":"example-peer","peer_name":"示例用户","last_message":"","last_message_at":0,"unread_count":0,"handoff":{"paused":true,"explicit":true,"resume_at":0,"version":"新的不透明版本","scope":"all"}}}\n\nPUT /api/v1/chat/sessions/handoff\n\n{"account_id":"example-account","chat_id":"example-chat","mode":"ai","version":"从最新响应原样取得"}\n\n{"session":{"account_id":"example-account","chat_id":"example-chat","peer_user_id":"example-peer","peer_name":"示例用户","last_message":"","last_message_at":0,"unread_count":0,"handoff":{"paused":false,"explicit":false,"resume_at":0,"version":"更新后的不透明版本","scope":""}}}'}</pre>
    <p>mode=human 暂停该会话全部自动回复，不影响发货、改价等独立任务。沿用账号人工暂停时长；配置为 0 只关闭原自动触发，显式接管仍生效并显示“手动恢复”。resume_at 是预计恢复的 Unix 秒；暂停且为 0 时需要手动恢复。状态仅存内存，服务重启或账号运行时重建会清除。</p>
    <p>mode=ai 只清除该会话的人工门禁，不开启禁用或未配置的 Agent、不解除账号安全暂停、不改变优先级、不补发或重放消息。重复同目标操作不会延长暂停。尚未提交的轮次按既有合同取消；已经提交且不可中断的投递可能完成，不能撤回已发送消息。</p>
    <p>建议请求等待上限 30 秒；超时或取消等待不表示服务器未执行，不要自动反向切换，应重新查询确认。400 参数无效，401 未认证，403 缺少权限或账号越权，404 该账号下会话不存在，409 会话版本已变化，503 运行时不可用，500 本地读取失败。错误统一为 error 信封，409 后读取最新状态并由用户明确重试。</p>
    <pre className="overflow-x-auto rounded-lg bg-slate-50 p-3 text-xs">{'HTTP 409\n{"code":"conflict","message":"会话接管状态已变化，请刷新后重试"}'}</pre>
    <p>完整契约见仓库 api/openapi.yaml；既有通用管理 API 说明在 docs/wiki/管理API.zh-CN.md（英文 Admin-API.md）。文档入口：产品“外部 API 管理”页面的“会话接管 API 文档”。</p>
  </div>
</details>;

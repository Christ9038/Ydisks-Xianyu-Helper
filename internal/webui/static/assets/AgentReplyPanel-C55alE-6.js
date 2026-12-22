import{a as u,j as t}from"./react-vendor-Bf9ELcll.js";import{u as g,A as x,a as _,i as f,b}from"./AgentConfigFields-CsvwN6Mr.js";import{T as y}from"./rules-reply-controls-Cm4AqG_-.js";import{d as h}from"./icons-vendor-hgtyHLyz.js";import"./api-COAtsEAs.js";import"./chat-api-rF_7heXU.js";import"./vendor-MPw9mnqr.js";import"./item-template-clone-D6fbK6Ox.js";import"./item-location-picker-DfbZvgp3.js";const A=2500,k=`方向：助手向你配置的 Agent/工作流地址发起出站 POST JSON；工作流同步返回回复，不需要反向调用助手发送 API。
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
摘要只有 token_configured，不返回令牌；cookie_id 固定为空。访问令牌不能调用个人配置 API，工作流无需调用这些管理接口。`,T=(s,r)=>{const a=b(r),e=f(r),n=e?_(r).replace(" 地址",""):a?"模型服务":"Agent ";switch(s.status){case"ok":return e?`连接成功（${s.duration_ms} ms）：${n} 已正常回复`:a?`连接成功（${s.duration_ms} ms）：${s.reply_count>0?"模型已正常回复":"模型已响应但没有文字回复"}`:`连接成功（${s.duration_ms} ms）：${s.handled?"接手":"不接手"}，${s.working?"仍在处理":"已完成"}，返回 ${s.reply_count} 条回复`;case"http_error":return`${n}返回了 HTTP ${s.status_code}，请检查地址、${e?"应用 API Key":a?"密钥与模型名称":"访问令牌"}`;case"invalid_response":return e?`${n} 没有返回文字回复，请检查应用是否发布`:"Agent 返回的内容不符合协议，请检查响应 JSON";default:return`无法连接到${n}，请检查地址、网络和出站限制`}},R=({accountID:s,personal:r=!1})=>{const a=r?"personal":s,e=g(a,r?"personal":"account"),{form:n,settings:o,toast:i,dismissToast:l}=e;u.useEffect(()=>{if(!i)return;const p=window.setTimeout(l,A);return(()=>window.clearTimeout(p))},[i,l]);const c=n.protocol==="v1",m=(o==null?void 0:o.token_configured)===!0,d=e.loading||e.submitting;return t.jsxs("section",{className:"bg-white rounded-xl border border-gray-100 p-6 shadow-sm space-y-5",children:[t.jsxs("div",{className:"flex items-start gap-2 text-sm text-blue-700 bg-blue-50 px-4 py-2 rounded-xl",children:[t.jsx(h,{className:"w-4 h-4 mt-0.5 shrink-0"}),t.jsxs("span",{children:[r?"个人全局 Agent 默认关闭，仅覆盖你有权限的账号；分组、账号 Agent 或关键词已处理时不会重复回复。":"开启后，没有命中关键词的买家消息（文字或图片）会转发给你自己的 Agent 或大模型服务，并把回复发回给买家。","优先级：商品首次回复 → 关键词 → Agent → AI → 默认回复。Agent 不接手或请求失败时，会继续走 AI 与默认回复。Agent 的回复不会触发自动改价。 选择 Dify、FastGPT、OpenAI 兼容或 Anthropic 时，每批（合并后的）买家消息只发起一次请求（不轮询、最多回复一条文字），买家图片会随请求发送，平台不支持图片时降级为纯文字。"]})]}),!a&&t.jsx("div",{className:"text-center py-16 text-gray-400",children:"请先在右上角选择账号"}),a&&e.loadError&&t.jsxs("div",{className:"text-sm text-red-600 bg-red-50 px-4 py-2 rounded-xl flex items-center justify-between gap-3",children:[t.jsxs("span",{children:["加载失败：",e.loadError]}),t.jsx("button",{onClick:(()=>void e.reload()),className:"font-bold underline",children:"重试"})]}),a&&!e.loadError&&t.jsxs("div",{className:"space-y-5",children:[t.jsx(x,{form:n,tokenConfigured:m,disabled:e.loading,idPrefix:r?"personal-agent":"agent",enabledLabel:r?"启用个人全局 Agent":"启用 Agent 回复",onUpdate:e.updateForm,onTokenValueChange:e.setTokenValue,onBeginReplaceToken:e.beginReplaceToken,onMarkClearToken:e.markClearToken,onKeepToken:e.keepToken}),e.testResult&&t.jsx("div",{role:"status",className:`text-sm px-4 py-3 rounded-xl ${e.testResult.status==="ok"?"bg-green-50 text-green-700":"bg-red-50 text-red-600"}`,children:T(e.testResult,n.protocol)}),t.jsxs("div",{className:"flex justify-end gap-3",children:[t.jsx("button",{onClick:(()=>void e.test()),disabled:d||e.testing,className:"px-5 py-3 rounded-2xl font-bold bg-gray-100 hover:bg-gray-200 text-gray-700 disabled:opacity-50",children:e.testing?"测试中…":"测试连接"}),t.jsx("button",{onClick:(()=>void e.save()),disabled:d,className:"ios-btn-primary px-6 py-3 rounded-2xl font-extrabold disabled:opacity-50",children:e.submitting?"保存中…":"保存"})]}),c&&t.jsxs("details",{className:"text-sm text-gray-600",children:[t.jsx("summary",{className:"cursor-pointer font-bold text-gray-700",children:"Agent 接口协议"}),t.jsx("pre",{className:"mt-3 p-4 bg-gray-50 rounded-xl overflow-x-auto text-xs whitespace-pre-wrap break-all",children:k})]})]}),t.jsx(y,{toast:i})]})};export{R as default};

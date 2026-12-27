import { describe,expect,test } from 'vitest';
import type { NotificationChannel } from './api';
import { buildNotificationPayload,channelPreservesConfig,emptyNotificationForm,isCurrentNotificationRequest,manualNotificationChannelTypes,normalizeNotificationForm,notificationErrorMessage,notificationEventSummary,notificationEvents,notificationChannelTypes,validateNotificationForm,validateSmtpSettings } from './state';
import type { NotificationForm } from './types';

// createForm 创建通知渠道校验使用的最小表单对象。
const createForm = (overrides: Partial<NotificationForm> = {}): NotificationForm => ({
  name: '测试渠道', type: 'bark', enabled: true, config: { server_url: 'https://api.day.app', device_key: 'device-key' }, event_types: [], account_ids: [], ...overrides,
});

test('通知渠道校验阻止缺少名称和必填配置',
  // 渠道表单测试验证名称、渠道凭据和成功保存请求体。
  () => {
    expect(validateNotificationForm(createForm({ name: '' }))).toBe('请填写渠道名称');
    expect(validateNotificationForm(createForm({ config: {} }))).toContain('Device Key');
    expect(validateNotificationForm(createForm({ config: { device_key: 'device-key' } }))).toBe('');
    expect(validateNotificationForm(createForm())).toBe('');
    expect(buildNotificationPayload(createForm({ event_types: ['account_offline'] })).event_types).toEqual(['account_offline']);
  });

test('通知事件摘要为空时表示订阅全部事件',
  // 事件摘要测试验证空选择和多事件选择的展示语义。
  () => {
    expect(notificationEventSummary([])).toBe('全部事件');
    expect(notificationEventSummary(['account_offline', 'system_error'])).toBe('掉线通知、系统错误');
    expect(notificationEventSummary(['chat_message_received'])).toBe('新消息');
    expect(notificationEvents.find(
      // event 是当前待匹配的通知事件定义。
      event => event.value === 'chat_message_received',
    )?.description).toContain('同一会话短时间连续消息会合并');
  });

test('扫码飞书渠道不可手动新建但保留渠道元数据',
  // 渠道元数据测试验证扫码渠道的标签、空配置字段和新建选择过滤。
  () => {
    // feishuAppMeta 是扫码飞书渠道的静态展示配置。
    const feishuAppMeta = notificationChannelTypes.feishu_app;
    expect(feishuAppMeta.label).toBe('飞书机器人（扫码）');
    expect(feishuAppMeta.fields).toEqual([]);
    expect(feishuAppMeta.manualCreatable).toBe(false);
    expect(manualNotificationChannelTypes).not.toContain('feishu_app');
    expect(manualNotificationChannelTypes).toContain('feishu');
  });

test('旧版统一交易开关归一为自动化与人工处理开关',
  // 兼容测试验证旧渠道编辑后会展开四个自动化事件及人工处理事件。
  () => {
  // legacyChannel 是保存过旧版交易事件编码的渠道摘要。
  const legacyChannel = { id: 'legacy-channel', ...createForm({ event_types: ['delivery_result'] }) } as NotificationChannel;
  // normalized 是编辑器展示的细分事件集合。
  const normalized = normalizeNotificationForm(legacyChannel, {});
  expect(normalized.event_types).toEqual(expect.arrayContaining([
    'automation_order_created', 'automation_order_paid', 'automation_buyer_reviewed', 'automation_review_missing_timeout',
    'manual_delivery_result', 'manual_intervention_required', 'order_refund',
  ]));
  expect(notificationEvents.filter(
    // event 是当前通知事件定义，用于统计自动化任务类别数量。
    event => event.value.startsWith('automation_'),
  )).toHaveLength(4);
  expect(notificationEventSummary(['manual_intervention_required'])).toBe('需要人工处理');
  expect(notificationEventSummary(['order_refund'])).toBe('退款通知');
  // 买家请求人工客服是独立类别，不属于自动化任务，也不被旧版统一交易开关展开。
  expect(notificationEventSummary(['chat_manual_requested'])).toBe('人工客服');
  expect(normalized.event_types).not.toContain('chat_manual_requested');
  });

test('通知请求代次拒绝过期响应',
  // 过期响应测试验证刷新或取消后旧请求不能覆盖当前状态。
  () => {
    expect(isCurrentNotificationRequest(5, 5)).toBe(true);
    expect(isCurrentNotificationRequest(4, 5)).toBe(false);
  });

test('通知表单覆盖各渠道归一化和独立 SMTP 校验',
  // 表单分支测试验证非邮件、继承 SMTP 和独立 SMTP 三条保存路径。
  () => {
    expect(emptyNotificationForm()).toMatchObject({ name: '', type: 'bark', enabled: true, config: {}, event_types: [] });
    // webhook 是非邮件渠道测试对象；即使摘要带了配置，编辑表单也不复制它，而是沿用服务端保存的配置。
    const webhook = { id: 'webhook-1', name: 'Webhook', type: 'webhook', config: { webhook_url: 'https://example.com' }, enabled: false } as NotificationChannel;
    // smtp 是继承或补全独立 SMTP 配置时使用的系统设置。
    const smtp = { smtp_server: 'smtp.example.com', smtp_port: 465, smtp_user: 'sender@example.com', smtp_password: 'secret', smtp_from_address: 'sender@example.com' };
    expect(normalizeNotificationForm(webhook, smtp)).toMatchObject({ name: 'Webhook', type: 'webhook', enabled: false, config: {}, preserveConfig: true, event_types: [] });
    // inherited 是未开启独立 SMTP 时的邮件渠道表单。
    const inherited = normalizeNotificationForm({ id: 'email-1', name: '邮件', type: 'email', config: { to_email: 'to@example.com' }, enabled: true }, smtp);
    expect(inherited.config).toMatchObject({ to_email: 'to@example.com', use_custom_smtp: false });
    expect(validateNotificationForm({ ...createForm(), type: 'email', config: { to_email: 'to@example.com', use_custom_smtp: true } })).toBe('请填写 独立 SMTP 服务器');
    // custom 是字段完整的独立 SMTP 邮件渠道表单。
    const custom = { ...createForm(), type: 'email' as const, config: { to_email: 'to@example.com', use_custom_smtp: true, smtp_server: 'smtp.example.com', smtp_port: 465, smtp_user: 'sender@example.com', smtp_password: 'secret', smtp_from_address: 'sender@example.com' } };
    expect(validateNotificationForm(custom)).toBe('');
    expect(buildNotificationPayload(custom).config).toMatchObject({ to_email: 'to@example.com', use_custom_smtp: true });
    expect(notificationErrorMessage(new Error('网络失败'), '备用错误')).toBe('网络失败');
    expect(notificationErrorMessage({}, '备用错误')).toBe('备用错误');
  });

test('已有渠道编辑默认沿用服务端配置，明确替换仍需提供必填项', /* 验证所有凭据由服务端保管的渠道类型的编辑与替换请求边界。 */ () => {
  // preservedTypes 是编辑时默认沿用服务端配置的全部渠道类型；邮件与扫码飞书应用渠道有各自的保留方式。
  const preservedTypes = (Object.keys(notificationChannelTypes) as NotificationChannel['type'][]).filter(channelPreservesConfig);
  expect(preservedTypes.sort()).toEqual(['agent_event', 'bark', 'dingtalk', 'feishu', 'telegram', 'webhook', 'wechat']);
  expect(channelPreservesConfig('email')).toBe(false);
  expect(channelPreservesConfig('feishu_app')).toBe(false);

  preservedTypes.forEach(/* type 是当前被验证的渠道类型。 */ type => {
    // form 模拟从脱敏渠道摘要打开，并将订阅改成系统错误。
    const form = normalizeNotificationForm({ id: `${type}-1`, ...createForm({ type, config: {}, event_types: ['system_error'] }) }, {});
    expect(form.config).toEqual({});
    expect(form.preserveConfig).toBe(true);
    expect(validateNotificationForm(form)).toBe('');
    expect(validateNotificationForm({ ...form, name: '' })).toBe('请填写渠道名称');
    expect(buildNotificationPayload(form)).toEqual({ name: '测试渠道', type, enabled: true, event_types: ['system_error'] });

    // replacement 表示用户明确选择重新填写整套配置，必填项缺失时仍被拦截。
    const replacement = { ...form, preserveConfig: false };
    // firstRequired 是该类型表单里的第一个必填字段。
    const firstRequired = notificationChannelTypes[type].fields.find(/* field 是该类型的配置字段定义。 */ field => field.required);
    expect(validateNotificationForm(replacement)).toContain(firstRequired?.label ?? '');
  });

  // updated 包含新配置测试值，仅用于验证 Bark 替换请求会带上完整配置。
  const updated = { ...createForm(), preserveConfig: false, config: { server_url: 'https://bark.example.invalid', device_key: 'fixture-key' } };
  expect(validateNotificationForm(updated)).toBe('');
  expect(buildNotificationPayload(updated).config).toEqual(updated.config);
  expect(validateNotificationForm({ ...updated, config: { server_url: 'https://bark.example.invalid' } })).toContain('Device Key');
});

test('Agent 事件渠道沿用配置时跳过密钥长度校验，替换时仍要求至少 16 位', /* 验证 agent_event 的密钥校验只作用于浏览器内新输入的配置。 */ () => {
  // form 是沿用服务端配置的 Agent 事件渠道编辑表单，浏览器内没有密钥。
  const form = normalizeNotificationForm({ id: 'agent-1', ...createForm({ type: 'agent_event', config: {} }) }, {});
  expect(validateNotificationForm(form)).toBe('');
  // replacement 是用户选择重新配置后的表单，密钥长度不足 16 位。
  const replacement = { ...form, preserveConfig: false, config: { webhook_url: 'http://127.0.0.1:8787/e', secret: 'short' } };
  expect(validateNotificationForm(replacement)).toBe('签名密钥至少需要 16 个字符');
  expect(validateNotificationForm({ ...replacement, config: { ...replacement.config, secret: 'fixture-secret-0123456789' } })).toBe('');
});

// 原有 SMTP 保留模式只发送收件地址，明确重新配置时才发送完整 SMTP 配置。
test('邮件编辑保留现有 SMTP，显式替换仍需完整配置', /* preservedSMTPTest 验证表单状态与请求载荷边界。 */ () => {
  // form 模拟旧版独立 SMTP 渠道，只在浏览器内保存非秘密编辑值。
  const form = createForm({ type: 'email', preserveSMTP: true, config: { to_email: 'new@example.com', use_custom_smtp: true } });
  expect(validateNotificationForm(form)).toBe('');
  expect(buildNotificationPayload(form)).toMatchObject({ email_recipient: 'new@example.com' });
  expect(buildNotificationPayload(form).config).toBeUndefined();
  expect(validateNotificationForm({ ...form, preserveSMTP: false })).toContain('SMTP 服务器');
  expect(validateNotificationForm({ ...form, config: {} })).toContain('收件邮箱');
  expect(buildNotificationPayload({ ...form, preserveSMTP: false, config: { to_email: 'new@example.com', use_custom_smtp: false } })).toMatchObject({ config: { to_email: 'new@example.com', use_custom_smtp: false } });
});

describe('Agent 事件渠道校验', /* 覆盖签名密钥长度边界。 */ () => {
  test('密钥不足 16 个字符被拒绝，足够时通过', /* 验证最短密钥规则。 */ () => {
    // base 是除密钥外已填写完整的表单。
    const base = { name: 'agent', type: 'agent_event' as const, enabled: true, event_types: [], account_ids: [] };
    expect(validateNotificationForm({ ...base, config: { webhook_url: 'http://127.0.0.1:8787', secret: 'short' } })).toContain('16');
    expect(validateNotificationForm({ ...base, config: { webhook_url: 'http://127.0.0.1:8787', secret: '0123456789abcdef' } })).toBe('');
  });
});

test('渠道地址字段必须是 http(s) 地址',
  // 地址格式测试验证非 http 前缀被拦截，沿用配置时不校验。
  () => {
    expect(validateNotificationForm(createForm({ config: { server_url: 'api.day.app', device_key: 'k' } }))).toBe('Bark 服务器（可选） 需要以 http:// 或 https:// 开头');
    expect(validateNotificationForm(createForm({ config: {}, preserveConfig: true }))).toBe('');
  });

test('系统 SMTP 校验列出缺项并允许整体清空',
  // SMTP 校验测试覆盖清空、缺项、已配置密码、清除密码、端口与发件地址。
  () => {
    // full 是完整配置。
    const full = { smtp_server: 's', smtp_user: 'u@x.com', smtp_password: 'p' };
    expect(validateSmtpSettings({})).toBe('');
    expect(validateSmtpSettings({ smtp_password_configured: true, smtp_port: 587 })).toBe('');
    expect(validateSmtpSettings({ smtp_server: 's' })).toBe('请填写 发件邮箱、邮箱密码 / 授权码');
    expect(validateSmtpSettings({ smtp_password: 'p' })).toBe('请填写 SMTP 服务器、发件邮箱');
    expect(validateSmtpSettings({ smtp_server: 's', smtp_user: 'u@x.com', smtp_password_configured: true })).toBe('');
    expect(validateSmtpSettings({ smtp_server: 's', smtp_user: 'u@x.com', smtp_password: '', smtp_password_configured: true })).toBe('请填写 邮箱密码 / 授权码');
    expect(validateSmtpSettings({ ...full, smtp_port: 70000 })).toContain('端口');
    expect(validateSmtpSettings({ ...full, smtp_from_address: 'abc' })).toBe('发件邮箱地址格式不正确');
    expect(validateSmtpSettings(full)).toBe('');
  });

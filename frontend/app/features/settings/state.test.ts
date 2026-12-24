import { expect,test } from 'vitest';
import type { SystemSettings } from './api';
import { aiBackupProtocolOf,aiDisableThinkingOf,aiProtocolOf,aiVisionEnabledOf,isCurrentAIConnectionTest,buildPersistableSettings,createCredentials,createCredentialsMessage,isCurrentSettingsRequest,validateCredentials } from './state';

// settingsFixture 是覆盖敏感字段过滤和系统配置保留字段的最小草稿。
const settingsFixture: SystemSettings = {
  log_level: 'info',
  smtp_password: 'secret',
  ai_api_key: 'api-key',
  renewal_log_retention_days: 15,
};

test('Settings 保存草稿只提交允许的系统配置字段',
  // 配置裁剪测试验证 SMTP 等兼容字段不会被系统设置批量接口覆盖。
  () => {
    expect(buildPersistableSettings(settingsFixture)).toEqual({ log_level: 'info', ai_api_key: 'api-key', renewal_log_retention_days: 15 });
  });

test('Settings 保存草稿不回写备用密钥的已配置标记',
  // 已配置标记只用于展示，回写会被服务端当成普通设置保存。
  () => {
    expect(buildPersistableSettings({ ai_backup_url: 'https://b', ai_backup_api_key_configured: true })).toEqual({ ai_backup_url: 'https://b' });
  });

test('登录凭据校验覆盖用户名、密码和确认密码边界',
  // 凭据校验测试验证所有前端可直接阻断的错误都在请求前返回。
  () => {
    expect(validateCredentials(createCredentials('ab'))).toContain('用户名');
    expect(validateCredentials({ ...createCredentials('admin'), current_password: '' })).toContain('当前密码');
    expect(validateCredentials({ ...createCredentials('admin'), current_password: 'old', new_password: 'short', confirm_password: 'short' })).toContain('8 个字符');
    expect(validateCredentials({ ...createCredentials('admin'), current_password: 'old', new_password: 'long-password', confirm_password: 'different' })).toContain('不一致');
    expect(validateCredentials({ ...createCredentials('admin'), current_password: 'old' })).toBe('');
    expect(createCredentialsMessage('success', '已保存')).toEqual({ type: 'success', text: '已保存' });
  });

test('Settings 请求代次拒绝过期响应和取消响应',
  // 请求边界测试验证刷新或组件卸载后旧响应不会覆盖当前状态。
  () => {
    // controller 是模拟组件卸载取消的控制器。
    const controller = new AbortController();
    expect(isCurrentSettingsRequest(2, 2, controller.signal)).toBe(true);
    expect(isCurrentSettingsRequest(1, 2, controller.signal)).toBe(false);
    controller.abort();
    expect(isCurrentSettingsRequest(2, 2, controller.signal)).toBe(false);
  });

test('AI 协议与图片识别开关归一，连接测试快照包含协议',
  // 归一测试验证未知协议回退 openai、字符串开关可识别，且切换协议会使旧测试结果失效。
  () => {
    expect(aiProtocolOf(null)).toBe('openai');
    expect(aiProtocolOf({ ai_api_protocol: 'gemini' })).toBe('openai');
    expect(aiProtocolOf({ ai_api_protocol: 'anthropic' })).toBe('anthropic');
    expect(aiBackupProtocolOf(null)).toBe('');
    expect(aiBackupProtocolOf({ ai_backup_protocol: '' })).toBe('');
    expect(aiBackupProtocolOf({ ai_backup_protocol: ' Anthropic ' })).toBe('anthropic');
    expect(aiBackupProtocolOf({ ai_backup_protocol: 'openai' })).toBe('openai');
    expect(aiBackupProtocolOf({ ai_backup_protocol: 'gemini' })).toBe('');
    expect(aiVisionEnabledOf(undefined)).toBe(false);
    expect(aiVisionEnabledOf({ ai_vision_enabled: true })).toBe(true);
    expect(aiVisionEnabledOf({ ai_vision_enabled: ' TRUE ' })).toBe(true);
    expect(aiVisionEnabledOf({ ai_vision_enabled: 'false' })).toBe(false);
    expect(aiDisableThinkingOf(undefined)).toBe(false);
    expect(aiDisableThinkingOf({ ai_disable_thinking: true })).toBe(true);
    expect(aiDisableThinkingOf({ ai_disable_thinking: ' TRUE ' })).toBe(true);
    expect(aiDisableThinkingOf({ ai_disable_thinking: 'false' })).toBe(false);
    // snapshot 是协议为 anthropic 的连接测试快照。
    const snapshot = { baseURL: 'https://u', apiKey: 'k', model: 'm', protocol: 'anthropic' as const };
    expect(isCurrentAIConnectionTest({ ai_api_url: 'https://u', ai_api_key: 'k', ai_model: 'm', ai_api_protocol: 'anthropic' }, snapshot, 'd')).toBe(true);
    expect(isCurrentAIConnectionTest({ ai_api_url: 'https://u', ai_api_key: 'k', ai_model: 'm' }, snapshot, 'd')).toBe(false);
  });

test('留空的密钥框表示沿用已保存密钥，不提交空串',
  // 空串在服务端表示清除密钥，设置页的占位文案承诺留空保留。
  () => {
    expect(buildPersistableSettings({ ai_api_key: '', ai_model: '' })).toEqual({ ai_model: '' });
  });

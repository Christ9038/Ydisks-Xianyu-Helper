import { Eye,EyeOff } from 'lucide-react';
import React from 'react';
import type { SystemSettings } from '../api';
import { aiBackupProtocolOf } from '../state';

/** AIBackupSectionProps 是备用模型配置区域的输入。 */
type AIBackupSectionProps = {
  /** settings 是页面当前的系统设置草稿。 */
  settings: SystemSettings;
  /** onChange 用新的草稿替换页面设置；只修改备用模型相关字段。 */
  onChange: (next: SystemSettings) => void;
};

// AIBackupSection 展示可选的备用 AI 模型配置；地址、模型和密钥都填写后，主模型故障时自动切换。
export const AIBackupSection: React.FC<AIBackupSectionProps> = ({ settings, onChange }) => {
  // showKey、setShowKey 控制备用密钥输入框是否明文显示，只影响当前页面，默认隐藏。
  const [showKey, setShowKey] = React.useState(false);

  return (
    <div className="space-y-4 rounded-xl border border-gray-200 p-4">
      <div>
        <p className="text-sm font-bold text-gray-800">备用模型（可选）</p>
        <p className="mt-1 text-xs leading-5 text-gray-500">
          地址、模型、密钥都填写后启用。主模型超时、网络错误或返回 5xx 时，本条消息立即改用备用模型回复；连续 3 次失败后切换到备用模型，之后每 30 分钟探测一次主模型，恢复后自动切回。429 和其他 4xx 不会触发切换。切换和切回都会发送“系统错误”类别的通知。
        </p>
      </div>

      <div className="space-y-2">
        <label htmlFor="ai-backup-protocol" className="block text-sm font-bold text-gray-800">接口协议</label>
        <select
          id="ai-backup-protocol"
          value={aiBackupProtocolOf(settings)}
          onChange={/* 当前回调切换备用协议，空值表示沿用主模型协议。 */ event => onChange({ ...settings, ai_backup_protocol: event.target.value })}
          className="w-full ios-input px-4 py-3 rounded-xl text-sm"
        >
          <option value="">与主模型相同</option>
          <option value="openai">OpenAI 兼容（chat/completions）</option>
          <option value="anthropic">Anthropic（Messages）</option>
        </select>
      </div>

      <div className="space-y-2">
        <label htmlFor="ai-backup-url" className="block text-sm font-bold text-gray-800">API 地址</label>
        <input
          id="ai-backup-url"
          type="text"
          value={settings.ai_backup_url || ''}
          onChange={/* 当前回调更新备用 API 地址。 */ event => onChange({ ...settings, ai_backup_url: event.target.value })}
          className="w-full ios-input px-4 py-3 rounded-xl text-sm"
          placeholder="留空表示不启用备用模型"
        />
      </div>

      <div className="space-y-2">
        <label htmlFor="ai-backup-key" className="block text-sm font-bold text-gray-800">API Key</label>
        <div className="relative">
          <input
            id="ai-backup-key"
            type={showKey ? 'text' : 'password'}
            value={settings.ai_backup_api_key || ''}
            onChange={/* 当前回调更新备用密钥草稿。 */ event => onChange({ ...settings, ai_backup_api_key: event.target.value })}
            className="w-full ios-input px-4 py-3 pr-12 rounded-xl font-mono text-sm"
            placeholder={settings.ai_backup_api_key_configured ? '已配置，如需替换请输入新密钥' : 'sk-...'}
          />
          <button
            type="button"
            aria-label={showKey ? '隐藏备用密钥' : '显示备用密钥'}
            onClick={/* 当前回调切换备用密钥的明文显示。 */ () => setShowKey(/* 当前回调基于上一次显示状态取反。 */ previous => !previous)}
            className="absolute right-3 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600 transition-colors"
          >
            {showKey ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
          </button>
        </div>
      </div>

      <div className="space-y-2">
        <label htmlFor="ai-backup-model" className="block text-sm font-bold text-gray-800">模型</label>
        <input
          id="ai-backup-model"
          type="text"
          value={settings.ai_backup_model || ''}
          onChange={/* 当前回调更新备用模型名称。 */ event => onChange({ ...settings, ai_backup_model: event.target.value })}
          className="w-full ios-input px-4 py-3 rounded-xl text-sm"
          placeholder="备用模型名称"
        />
      </div>
    </div>
  );
};

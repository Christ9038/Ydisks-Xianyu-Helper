import { Bot,Loader2,Save,Settings,X } from 'lucide-react';
import React from 'react';
import { createPortal } from 'react-dom';
import type { AccountDetail,AIReplySettings } from '../api';

// AccountAISettingsModalProps 描述账号 AI 设置弹窗需要的状态和回调。
export interface AccountAISettingsModalProps {
  // account 是当前正在编辑 AI 设置的账号。
  account: AccountDetail;
  // settings 是账号 AI 设置编辑草稿。
  settings: AIReplySettings;
  // saving 表示 AI 设置保存请求是否正在执行。
  saving: boolean;
  // onChange 更新 AI 设置草稿。
  onChange: (settings: AIReplySettings) => void;
  // onClose 关闭 AI 设置弹窗。
  onClose: () => void;
  // onSave 保存 AI 设置并刷新账号列表。
  onSave: () => void | Promise<void>;
}

// AccountAISettingsModal 渲染账号 AI 自动回复策略编辑界面。
export const AccountAISettingsModal: React.FC<AccountAISettingsModalProps> = ({ account, settings, saving, onChange, onClose, onSave }) => {
  // updateSettings 使用最新草稿合并单个 AI 字段变化。
  const updateSettings = (patch: Partial<AIReplySettings>) => onChange({ ...settings, ...patch });
  // handleEnabledChange 切换 AI 自动回复开关。
  const handleEnabledChange = () => updateSettings(settings.ai_enabled ? { ai_enabled: false, auto_adjust_price_enabled: false } : { ai_enabled: true });
  // handleAutoAdjustChange 切换真实订单自动改价开关，AI 议价关闭时不允许单独开启。
  const handleAutoAdjustChange = () => {
    if (!settings.ai_enabled) return;
    updateSettings({ auto_adjust_price_enabled: !settings.auto_adjust_price_enabled });
  };
  // handleOrderContextChange 切换“向 AI 提供买家订单阶段”开关，AI 回复关闭时不允许操作。
  const handleOrderContextChange = () => {
    if (!settings.ai_enabled) return;
    updateSettings({ order_context_enabled: !settings.order_context_enabled });
  };
  // handleHandoffChange 切换“AI 判断需要人工时通知人工客服”开关，AI 回复关闭时不允许操作。
  const handleHandoffChange = () => {
    if (!settings.ai_enabled) return;
    updateSettings({ handoff_enabled: !settings.handoff_enabled });
  };
  // handleDiscountPercentChange 更新最大折扣比例。
  const handleDiscountPercentChange = (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ max_discount_percent: parseInt(event.target.value, 10) || 0 });
  // handleDiscountAmountChange 更新最大折扣金额。
  const handleDiscountAmountChange = (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ max_discount_amount: parseInt(event.target.value, 10) || 0 });
  // handleBargainRoundsChange 更新最大砍价轮次。
  const handleBargainRoundsChange = (event: React.ChangeEvent<HTMLInputElement>) => updateSettings({ max_bargain_rounds: parseInt(event.target.value, 10) || 1 });
  // handlePromptChange 更新自定义 AI 提示词。
  const handlePromptChange = (event: React.ChangeEvent<HTMLTextAreaElement>) => updateSettings({ custom_prompts: event.target.value });
  // handleModeChange 更新账号 AI 工作模式。
  const handleModeChange = (mode: AIReplySettings['ai_mode']) => updateSettings({ ai_mode: mode });

  return createPortal(
    <div className="modal-overlay-centered">
      <div className="modal-container" style={{ maxWidth: '600px' }}>
        <div className="modal-header">
          <div>
            <h3 className="text-2xl font-extrabold text-gray-900 flex items-center gap-2"><Bot className="w-6 h-6 text-purple-500" />AI助手设置</h3>
            <p className="text-sm text-gray-500 mt-1">{account.nickname || account.remark || account.id}</p>
          </div>
          <button onClick={onClose} className="p-2 rounded-xl hover:bg-gray-100 transition-colors flex-shrink-0" aria-label="关闭 AI 设置"><X className="w-5 h-5 text-gray-500" /></button>
        </div>

        <div className="modal-body space-y-6">
          <div className="flex items-center justify-between p-4 bg-purple-50 rounded-xl">
            <div><div className="font-bold text-gray-900 flex items-center gap-2"><Bot className="w-4 h-4 text-purple-500" />启用 AI 自动回复</div><div className="text-xs text-gray-500">按下方模式处理买家消息</div></div>
            <button type="button" onClick={handleEnabledChange} className={`w-14 h-8 rounded-full transition-colors duration-300 relative ${settings.ai_enabled ? 'bg-brand' : 'bg-gray-300'}`} aria-label="切换 AI 自动回复">
              <span className={`absolute left-1 top-1 w-6 h-6 bg-on-accent rounded-full shadow-md transition-transform duration-300 ${settings.ai_enabled ? 'translate-x-6' : 'translate-x-0'}`} />
            </button>
          </div>

          <div className="space-y-3">
            <label className="block text-sm font-bold text-gray-700">工作模式</label>
            <div className="grid grid-cols-2 rounded-lg bg-gray-100 p-1" role="group" aria-label="AI 工作模式">
              <button type="button" onClick={/* 当前回调切换到仅砍价模式。 */ () => handleModeChange('bargain_only')} className={`min-h-10 rounded-md px-3 py-2 text-sm font-bold transition-colors ${settings.ai_mode === 'bargain_only' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}>仅砍价</button>
              <button type="button" onClick={/* 当前回调切换到全场景客服模式。 */ () => handleModeChange('full_service')} className={`min-h-10 rounded-md px-3 py-2 text-sm font-bold transition-colors ${settings.ai_mode === 'full_service' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500 hover:text-gray-800'}`}>全场景客服</button>
            </div>
            <p className="text-xs leading-5 text-gray-500">{settings.ai_mode === 'full_service' ? '未命中关键词时，AI 会处理商品咨询、发货、售后和砍价消息。' : '仅在识别到砍价意图时调用 AI，其他消息继续使用默认回复。'}</p>
          </div>

          <div className="flex items-center justify-between p-4 bg-amber-50 border border-amber-200 rounded-xl">
            <div className="pr-4"><div className="font-bold text-gray-900">自动执行 AI 报价改价</div><div className="text-xs text-gray-600 mt-1">AI 明确报价后，买家在 30 分钟内拍下对应商品时自动修改待付款订单价格。开启 AI 议价后，固定自动化规则改价将不能同时启用。</div></div>
            <button type="button" onClick={handleAutoAdjustChange} disabled={!settings.ai_enabled} className={`w-14 h-8 rounded-full transition-colors duration-300 relative flex-shrink-0 ${settings.auto_adjust_price_enabled ? 'bg-amber-500' : 'bg-gray-300'} ${!settings.ai_enabled ? 'opacity-50 cursor-not-allowed' : ''}`} aria-label="切换 AI 自动改价">
              <span className={`absolute left-1 top-1 w-6 h-6 bg-on-accent rounded-full shadow-md transition-transform duration-300 ${settings.auto_adjust_price_enabled ? 'translate-x-6' : 'translate-x-0'}`} />
            </button>
          </div>

          <div className="flex items-center justify-between p-4 bg-sky-50 border border-sky-200 rounded-xl">
            <div className="pr-4"><div className="font-bold text-gray-900">向 AI 提供买家订单阶段</div><div className="text-xs text-gray-600 mt-1">开启后，AI 能知道买家在当前商品下是未下单、已拍下未付款、已付款、已发货还是已完成，可在店铺规则中写“仅买家已付款时才提供教程”。只读取本地订单记录，可能滞后于平台；不会发送订单号、金额和收货信息。需要保密的内容仍建议走付款后自动发货。</div></div>
            <button type="button" onClick={handleOrderContextChange} disabled={!settings.ai_enabled} className={`w-14 h-8 rounded-full transition-colors duration-300 relative flex-shrink-0 ${settings.order_context_enabled ? 'bg-sky-500' : 'bg-gray-300'} ${!settings.ai_enabled ? 'opacity-50 cursor-not-allowed' : ''}`} aria-label="切换向 AI 提供买家订单阶段">
              <span className={`absolute left-1 top-1 w-6 h-6 bg-on-accent rounded-full shadow-md transition-transform duration-300 ${settings.order_context_enabled ? 'translate-x-6' : 'translate-x-0'}`} />
            </button>
          </div>

          <div className="flex items-center justify-between p-4 bg-rose-50 border border-rose-200 rounded-xl">
            <div className="pr-4"><div className="font-bold text-gray-900">AI 判断需要人工时通知我</div><div className="text-xs text-gray-600 mt-1">开启后，AI 在买家明确要求人工、涉及售后退款投诉，或无法确认答案时，会推送一条“人工客服”通知（与关键词转人工使用同一通知类别），并按账号的人工介入设置暂停该会话的 AI 回复，方便你第一时间接手。同一会话 10 分钟内只通知一次。</div></div>
            <button type="button" onClick={handleHandoffChange} disabled={!settings.ai_enabled} className={`w-14 h-8 rounded-full transition-colors duration-300 relative flex-shrink-0 ${settings.handoff_enabled ? 'bg-rose-500' : 'bg-gray-300'} ${!settings.ai_enabled ? 'opacity-50 cursor-not-allowed' : ''}`} aria-label="切换 AI 判断需要人工时通知">
              <span className={`absolute left-1 top-1 w-6 h-6 bg-on-accent rounded-full shadow-md transition-transform duration-300 ${settings.handoff_enabled ? 'translate-x-6' : 'translate-x-0'}`} />
            </button>
          </div>

          <div className="border-t border-gray-200 pt-6">
            <h3 className="text-lg font-bold text-gray-900 mb-4">砍价策略</h3>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
              <div><label className="block text-sm font-bold text-gray-700 mb-2">最大折扣比例 (%)</label><input type="number" value={settings.max_discount_percent} onChange={handleDiscountPercentChange} className="w-full ios-input px-4 py-3 rounded-xl" min="0" max="100" /><p className="text-xs text-gray-500 mt-1">例如：10 表示最多降价 10%；设为 0 表示不允许降价</p></div>
              <div><label className="block text-sm font-bold text-gray-700 mb-2">最大折扣金额 (元)</label><input type="number" value={settings.max_discount_amount} onChange={handleDiscountAmountChange} className="w-full ios-input px-4 py-3 rounded-xl" min="0" /><p className="text-xs text-gray-500 mt-1">例如：100 表示最多降价 100 元；设为 0 表示不允许降价</p></div>
              <div><label className="block text-sm font-bold text-gray-700 mb-2">最大砍价轮次</label><input type="number" value={settings.max_bargain_rounds} onChange={handleBargainRoundsChange} className="w-full ios-input px-4 py-3 rounded-xl" min="1" max="10" /><p className="text-xs text-gray-500 mt-1">买家最多可以砍价的次数</p></div>
            </div>
          </div>

          <div><label className="block text-sm font-bold text-gray-700 mb-2">{settings.ai_mode === 'full_service' ? '店铺客服规则（可选）' : '自定义提示词（可选）'}</label><textarea value={settings.custom_prompts} onChange={handlePromptChange} placeholder={settings.ai_mode === 'full_service' ? '例如：现货商品 24 小时内发货；不确定的问题请引导买家联系人工客服。' : '例如：回复时保持礼貌专业，使用简洁的语言。'} className="w-full ios-input px-4 py-3 rounded-xl h-40 resize-none" /></div>
          <div className="bg-blue-50 border border-blue-200 rounded-xl p-4">
            <h4 className="font-bold text-blue-900 mb-2 flex items-center gap-2"><Settings className="w-4 h-4" />AI如何工作</h4>
            <ul className="text-xs text-blue-800 space-y-1"><li>• 关键词回复仍然优先于 AI</li><li>• 全场景模式会结合商品信息和店铺规则回答</li><li>• 砍价消息始终受折扣和轮次限制</li><li>• 只有开启自动改价后，已发送给买家的有效报价才会用于真实订单改价</li></ul>
          </div>
        </div>

        <div className="modal-footer"><div className="flex gap-3 w-full">
          <button onClick={onClose} className="flex-1 px-6 py-3 rounded-xl font-bold bg-gray-100 text-gray-700 hover:bg-gray-200 transition-colors" disabled={saving}>取消</button>
          <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void onSave()} className="flex-1 ios-btn-primary px-6 py-3 rounded-xl font-bold flex items-center justify-center gap-2" disabled={saving}>{saving ? <Loader2 className="w-4 h-4 animate-spin" /> : <Save className="w-4 h-4" />}{saving ? '保存中...' : '保存'}</button>
        </div></div>
      </div>
    </div>,
    document.body,
  );
};

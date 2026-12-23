import { Bell,Check,Eye,EyeOff,Link2,Loader2,QrCode,X } from 'lucide-react';
import React,{ Suspense } from 'react';
import { createPortal } from 'react-dom';
import { enableCustomSMTP } from '../../../../notificationEmailConfig';
import type { NotificationAccountOption,NotificationChannel,NotificationChannelType,NotificationEventType,SystemSettings } from '../api';
import { channelPreservesConfig,manualNotificationChannelTypes,notificationChannelTypes } from '../state';
import type { NotificationForm } from '../types';
import type { FeishuBindingPanelProps } from './FeishuBindingPanel';
import { NotificationEventSelector } from './NotificationEventSelector';

// FeishuAddMode 是新建飞书机器人渠道的两种连接方式：link 为手动填写 Webhook 链接（基本方式），scan 为扫码授权后自动创建应用机器人；两者共用名称、通知内容和启用状态。
type FeishuAddMode = 'scan' | 'link';

// NotificationChannelModalProps 描述渠道编辑弹窗所需的状态和回调。
export interface NotificationChannelModalProps {
  // showModal 表示弹窗是否打开。
  showModal: boolean;
  // editing 表示当前编辑的渠道，新增时为空。
  editing: NotificationChannel | null;
  // form 是当前渠道表单值。
  form: NotificationForm;
  // setForm 更新渠道表单值。
  setForm: React.Dispatch<React.SetStateAction<NotificationForm>>;
  // smtp 是系统 SMTP 配置，用于填充独立 SMTP 初始值。
  smtp: SystemSettings;
  // showChannelSmtpPassword 表示是否显示独立 SMTP 密码。
  showChannelSmtpPassword: boolean;
  // setShowChannelSmtpPassword 切换独立 SMTP 密码显示状态。
  setShowChannelSmtpPassword: React.Dispatch<React.SetStateAction<boolean>>;
  // saving 表示渠道保存请求是否正在执行。
  saving: boolean;
  // onClose 关闭弹窗。
  onClose: () => void;
  // onSave 提交渠道表单。
  onSave: () => void | Promise<void>;
  // error 是保存前校验失败的原因，显示在保存按钮旁。
  error?: string;
  // feishuBindingPanel 是应用壳按需加载的扫码绑定面板；未注入时飞书只提供链接添加。
  feishuBindingPanel?: React.ComponentType<FeishuBindingPanelProps>;
  // onFeishuBound 在扫码绑定成功后接收新渠道主键，供页面刷新渠道列表。
  onFeishuBound?: (channelID: number) => void;
  // accountOptions 是可勾选绑定的账号；与账号管理编辑页的「通知渠道绑定」读写同一份数据。
  accountOptions?: NotificationAccountOption[];
  // accountsStatus 是账号选项加载状态，非 ready 时不提交绑定变更。
  accountsStatus?: 'loading' | 'ready' | 'error';
  // onRetryAccounts 在账号选项加载失败时重试。
  onRetryAccounts?: () => void | Promise<void>;
}

// NotificationChannelModal 渲染渠道字段、SMTP 覆盖项和事件绑定表单。
export const NotificationChannelModal: React.FC<NotificationChannelModalProps> = ({ showModal, editing, form, setForm, smtp, showChannelSmtpPassword, setShowChannelSmtpPassword, saving, onClose, onSave, error, feishuBindingPanel: FeishuBindingPanel, onFeishuBound, accountOptions = [], accountsStatus = 'ready', onRetryAccounts }) => {
  // feishuMode 保存新建飞书渠道当前选择的连接方式；每次弹窗重新打开时回到链接方式。
  const [feishuMode, setFeishuMode] = React.useState<FeishuAddMode>('link');
  // formLocked 表示扫码会话进行中或已成功，此时共用表单（名称、类型、通知内容、启用状态）只读，避免与已提交的会话参数不一致。
  const [formLocked, setFormLocked] = React.useState(false);
  // wasShown 记录上一次渲染时弹窗是否打开，用于在重新打开的那次渲染中重置添加方式。
  const [wasShown, setWasShown] = React.useState(showModal);
  if (wasShown !== showModal) {
    setWasShown(showModal);
    if (showModal) setFeishuMode('link');
  }
  // scanMode 表示当前是否处于“新建飞书渠道 + 扫码授权”连接方式；编辑已有渠道或面板不可用时始终为 false。
  const scanMode = !editing && form.type === 'feishu' && feishuMode === 'scan' && FeishuBindingPanel !== undefined;
  // keepingConfig 表示沿用服务端已有的渠道配置，编辑器只展示通知设置。
  const keepingConfig = form.preserveConfig === true;
  // canReplaceConfig 表示当前正在编辑一个可沿用配置的已有渠道，且表单类型仍是它的原类型，此时才提供沿用/重新配置开关。
  const canReplaceConfig = editing !== null && channelPreservesConfig(editing.type) && form.type === editing.type;
  // meta 是当前渠道类型对应的字段和指南。
  const meta = notificationChannelTypes[form.type];
  // handleNameChange 更新渠道名称。
  const handleNameChange = (event: React.ChangeEvent<HTMLInputElement>) => setForm(
    // nextFormUpdater 使用函数式更新名称字段。
    current => ({ ...current, name: event.target.value }),
  );
  // handleTypeChange 切换渠道类型并清空旧类型配置。
  const handleTypeChange = (event: React.MouseEvent<HTMLButtonElement>) => {
    // type 是按钮数据属性中的目标渠道类型。
    const type = event.currentTarget.dataset.type as NotificationChannelType | undefined;
    if (!type || type === form.type) return;
    setForm(
      // nextFormUpdater 清空其他类型的输入，切回已有渠道的原类型时继续沿用它的服务端配置。
      current => ({ ...current, type, config: {}, preserveSMTP: false, preserveConfig: editing !== null && channelPreservesConfig(type) && editing.type === type }),
    );
  };
  // handleConfigFieldChange 更新普通或独立 SMTP 配置字段。
  const handleConfigFieldChange = (event: React.ChangeEvent<HTMLInputElement>) => {
    // key 是输入框数据属性中的配置字段名。
    const key = event.currentTarget.dataset.field;
    if (!key) return;
    setForm(
      // nextFormUpdater 使用函数式更新配置字段。
      current => ({ ...current, config: { ...current.config, [key]: event.target.value } }),
    );
  };
  // handleToggleCustomSMTP 切换邮件渠道是否使用独立 SMTP。
  const handleToggleCustomSMTP = () => setForm(
    // nextFormUpdater 使用函数式更新 SMTP 来源模式。
    current => ({ ...current, config: current.config.use_custom_smtp === true ? { ...current.config, use_custom_smtp: false } : enableCustomSMTP(current.config, smtp) }),
  );
  // handleChannelTlsChange 切换独立 SMTP 的 STARTTLS 并保持模式互斥。
  const handleChannelTlsChange = (event: React.ChangeEvent<HTMLInputElement>) => setForm(
    // nextFormUpdater 使用函数式更新独立 SMTP 的 TLS/SSL 互斥字段。
    current => ({ ...current, config: { ...current.config, smtp_use_tls: event.target.checked, smtp_use_ssl: event.target.checked ? false : current.config.smtp_use_ssl } }),
  );
  // handleChannelSslChange 切换独立 SMTP 的 SSL 并保持模式互斥。
  const handleChannelSslChange = (event: React.ChangeEvent<HTMLInputElement>) => setForm(
    // nextFormUpdater 使用函数式更新独立 SMTP 的 SSL/TLS 互斥字段。
    current => ({ ...current, config: { ...current.config, smtp_use_ssl: event.target.checked, smtp_use_tls: event.target.checked ? false : current.config.smtp_use_tls } }),
  );
  // handleToggleEvent 使用函数式更新切换事件绑定。
  const handleToggleEvent = (event: NotificationEventType) => setForm(
    // nextFormUpdater 使用函数式更新事件绑定集合。
    current => ({ ...current, event_types: current.event_types.includes(event) ? current.event_types.filter(
      // item 是待保留的已有事件值。
      item => item !== event,
    ) : [...current.event_types, event] }),
  );
  // handleToggleEnabled 使用函数式更新切换渠道启用状态。
  const handleToggleEnabled = () => setForm(
    // nextFormUpdater 使用函数式更新启用状态。
    current => ({ ...current, enabled: !current.enabled }),
  );
  // handleToggleAccount 使用函数式更新切换某账号与当前渠道的绑定。
  const handleToggleAccount = (event: React.ChangeEvent<HTMLInputElement>) => {
    // accountID 是复选框数据属性中的账号标识。
    const accountID = event.currentTarget.dataset.account;
    if (!accountID) return;
    setForm(
      // nextFormUpdater 使用函数式更新账号绑定集合。
      current => ({ ...current, account_ids: current.account_ids.includes(accountID) ? current.account_ids.filter(/* id 是已绑定的账号标识。 */ id => id !== accountID) : [...current.account_ids, accountID] }),
    );
  };
  // handleRetryAccounts 重试加载账号选项。
  const handleRetryAccounts = () => void onRetryAccounts?.();
  // handleToggleChannelPassword 切换独立 SMTP 密码明文显示。
  const handleToggleChannelPassword = () => setShowChannelSmtpPassword(
    // nextPasswordState 使用函数式更新密码显示状态。
    value => !value,
  );
  // handleFeishuModeChange 切换飞书连接方式；离开扫码授权会卸载面板并取消进行中的绑定。
  const handleFeishuModeChange = (event: React.MouseEvent<HTMLButtonElement>) => setFeishuMode(event.currentTarget.dataset.mode === 'link' ? 'link' : 'scan');
  // renderGuideStep 渲染当前渠道指南中的单个步骤。
  const renderGuideStep = (step: string, index: number) => <li key={index}>{step}</li>;

  if (!showModal) return null;

  return createPortal(
    <div className="modal-overlay">
      <div className="modal-container" style={{ maxWidth: '36rem' }}>
        <div className="flex shrink-0 items-center justify-between gap-3 border-b border-gray-100 px-4 py-3 sm:px-6 sm:py-5"><h3 className="text-xl font-extrabold text-gray-900">{editing ? '编辑通知渠道' : '新建通知渠道'}</h3><button type="button" aria-label="关闭" onClick={onClose} className="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl bg-gray-100 hover:bg-gray-200"><X className="w-5 h-5 text-gray-600" /></button></div>
        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4 sm:px-6 sm:py-5">
          <fieldset disabled={formLocked} className="m-0 min-w-0 space-y-5 border-0 p-0">
            <div className="space-y-2"><label className="block text-sm font-bold text-gray-800">渠道名称</label><input type="text" value={form.name} onChange={handleNameChange} placeholder="例如：我的 Bark" className="w-full ios-input px-4 py-3 rounded-xl text-sm" /></div>
          <div className="space-y-2">
            <label className="block text-sm font-bold text-gray-800">渠道类型</label>
            <div className="grid grid-cols-3 sm:grid-cols-4 gap-2">
              {manualNotificationChannelTypes.map(
                // type 是当前渠道类型选择项。
                type => {
                  // channelMeta 是当前类型的展示元数据。
                  const channelMeta = notificationChannelTypes[type];
                  // TypeIcon 是当前类型的图标组件。
                  const TypeIcon = channelMeta.icon;
                  // selected 表示当前类型是否已选中。
                  const selected = form.type === type;
                  return <button key={type} data-type={type} type="button" onClick={handleTypeChange} className={`p-3 rounded-xl border-2 flex flex-col items-center gap-1.5 transition-all ${selected ? 'border-brand bg-blue-50' : 'border-gray-100 hover:border-gray-300'}`}><TypeIcon className={`w-5 h-5 ${selected ? 'text-brand' : 'text-gray-500'}`} /><span className={`text-xs font-bold ${selected ? 'text-brand' : 'text-gray-600'}`}>{channelMeta.label}</span></button>;
                },
              )}
            </div>
          </div>
          </fieldset>
          {!editing && form.type === 'feishu' && FeishuBindingPanel && (
            <div className="space-y-2">
              <label className="block text-sm font-bold text-gray-800">连接方式</label>
              <div role="tablist" aria-label="飞书机器人连接方式" className="grid grid-cols-2 gap-2 rounded-xl bg-gray-100 p-1">
                <button type="button" role="tab" aria-selected={feishuMode === 'link'} data-mode="link" onClick={handleFeishuModeChange} className={`flex items-center justify-center gap-1.5 rounded-lg py-2 text-sm font-bold transition-colors ${feishuMode === 'link' ? 'bg-white text-brand shadow-sm' : 'text-gray-600 hover:text-gray-800'}`}><Link2 className="h-4 w-4" />Webhook 链接</button>
                <button type="button" role="tab" aria-selected={feishuMode === 'scan'} data-mode="scan" onClick={handleFeishuModeChange} className={`flex items-center justify-center gap-1.5 rounded-lg py-2 text-sm font-bold transition-colors ${feishuMode === 'scan' ? 'bg-white text-brand shadow-sm' : 'text-gray-600 hover:text-gray-800'}`}><QrCode className="h-4 w-4" />扫码授权</button>
              </div>
            </div>
          )}
          {scanMode && FeishuBindingPanel && <Suspense fallback={<div className="flex justify-center py-10"><Loader2 className="h-6 w-6 text-brand animate-spin" /></div>}><FeishuBindingPanel form={{ name: form.name, eventTypes: form.event_types, enabled: form.enabled, accountIds: accountsStatus === 'ready' ? form.account_ids : undefined }} onSuccess={onFeishuBound} onClose={onClose} onLockChange={setFormLocked} /></Suspense>}
          {canReplaceConfig && (
            <div className="rounded-xl border border-blue-100 bg-blue-50 p-4 text-sm">
              <p>{keepingConfig ? `保存时会沿用已有的 ${meta.label} 配置。` : `保存会替换整套 ${meta.label} 配置，请重新填写必填项。`}</p>
              <button
                type="button"
                className="mt-2 font-bold text-blue-700"
                onClick={/* 切换时清空草稿，避免取消替换后再提交新凭据。 */ () => setForm(
                  /* current 是正处于保留或替换模式的渠道表单。 */ current => ({ ...current, config: {}, preserveConfig: !keepingConfig }),
                )}
              >
                {keepingConfig ? `重新配置 ${meta.label}` : '沿用原配置'}
              </button>
            </div>
          )}
          {!scanMode && !keepingConfig && <div className="rounded-xl bg-amber-50 border border-amber-200 p-4 space-y-2"><div className="flex items-center gap-2"><Bell className="w-4 h-4 text-amber-600" /><span className="text-sm font-bold text-amber-800">{form.type === 'feishu_app' ? '关于扫码授权的渠道' : `如何获取 ${meta.label} 配置？`}</span></div><ol className="space-y-1.5 text-xs text-amber-900/90 leading-5 list-decimal pl-5">{meta.guide.steps.map(renderGuideStep)}</ol>{meta.guide.urlFormat && <div className="text-xs text-amber-900/90"><span className="font-bold">格式示例：</span><code className="mt-1 block bg-amber-100/70 px-2.5 py-1.5 rounded-lg break-all font-mono text-[11px]">{meta.guide.urlFormat}</code></div>}{meta.guide.note && <p className="text-xs text-amber-800/80 leading-5 pt-1">💡 {meta.guide.note}</p>}</div>}
          {!scanMode && !keepingConfig && <div className="space-y-3">
            {meta.fields.map(
              // field 是当前渠道配置字段。
              field => <div key={field.key} className="space-y-2"><label className="block text-sm font-bold text-gray-800">{field.label}{field.required && <span className="text-red-500 ml-1">*</span>}</label><input data-field={field.key} type={field.type === 'password' ? 'password' : field.type === 'number' ? 'number' : 'text'} value={String(form.config[field.key] || '')} onChange={handleConfigFieldChange} placeholder={field.placeholder} className="w-full ios-input px-4 py-3 rounded-xl text-sm" />{field.help && <p className="text-xs text-gray-500">{field.help}</p>}</div>,
            )}
          </div>}
          {form.type === 'email' && form.preserveSMTP && (
            <div className="rounded-xl border border-blue-100 bg-blue-50 p-4 text-sm">
              <p>保留已保存的 SMTP 配置（{form.config.use_custom_smtp ? '自定义发件配置' : '继承系统配置'}），本次仅更新收件邮箱和渠道信息。</p>
              <button type="button" className="mt-2 font-bold text-blue-700" onClick={/* replaceSMTPAction 明确切换为整套 SMTP 替换，已有秘密不会回填到浏览器。 */ () => setForm(/* replaceSMTPForm 清除保留模式并准备完整的新配置。 */ current => ({ ...current, preserveSMTP: false, config: { to_email: current.config.to_email, use_custom_smtp: false } }))}>重新配置 SMTP</button>
            </div>
          )}
          {form.type === 'email' && !form.preserveSMTP && (
            <div className="overflow-hidden rounded-2xl border border-blue-100 bg-blue-50/40">
              <div className="flex items-center justify-between gap-4 p-4"><div><div className="text-sm font-extrabold text-gray-900">SMTP 来源</div><p className="mt-1 text-xs leading-5 text-gray-500">{form.config.use_custom_smtp === true ? '当前渠道使用一套完整、独立的发件配置。' : '当前渠道完整继承系统 SMTP，只单独设置收件邮箱。'}</p></div><button type="button" onClick={handleToggleCustomSMTP} className={`relative h-7 w-12 shrink-0 rounded-full transition-colors ${form.config.use_custom_smtp === true ? 'bg-brand' : 'bg-gray-300'}`} aria-label="使用独立 SMTP"><span className={`absolute left-1 top-1 h-5 w-5 rounded-full bg-on-accent shadow-sm transition-transform ${form.config.use_custom_smtp === true ? 'translate-x-5' : ''}`} /></button></div>
              {form.config.use_custom_smtp === true && (
                <div className="space-y-4 border-t border-blue-100 bg-white/80 p-4">
                  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2"><div className="space-y-2"><label className="block text-sm font-bold text-gray-800">SMTP 服务器 <span className="text-red-500">*</span></label><input data-field="smtp_server" type="text" value={String(form.config.smtp_server || '')} onChange={handleConfigFieldChange} placeholder="smtp.qq.com" className="w-full ios-input px-4 py-3 rounded-xl text-sm" /></div><div className="space-y-2"><label className="block text-sm font-bold text-gray-800">SMTP 端口 <span className="text-red-500">*</span></label><input data-field="smtp_port" type="number" value={String(form.config.smtp_port || 587)} onChange={handleConfigFieldChange} placeholder="587" className="w-full ios-input px-4 py-3 rounded-xl text-sm" /></div></div>
                  <div className="space-y-2"><label className="block text-sm font-bold text-gray-800">登录邮箱 <span className="text-red-500">*</span></label><input data-field="smtp_user" type="email" value={String(form.config.smtp_user || '')} onChange={handleConfigFieldChange} placeholder="your-email@qq.com" className="w-full ios-input px-4 py-3 rounded-xl text-sm" /></div>
                  <div className="space-y-2"><label className="block text-sm font-bold text-gray-800">密码 / 授权码 <span className="text-red-500">*</span></label><div className="relative"><input data-field="smtp_password" type={showChannelSmtpPassword ? 'text' : 'password'} value={String(form.config.smtp_password || '')} onChange={handleConfigFieldChange} placeholder="输入密码或授权码" className="w-full ios-input px-4 py-3 pr-12 rounded-xl text-sm" /><button type="button" onClick={handleToggleChannelPassword} className="absolute right-3 top-1/2 -translate-y-1/2 p-2 text-gray-400 hover:text-gray-600">{showChannelSmtpPassword ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}</button></div></div>
                  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2"><div className="space-y-2"><label className="block text-sm font-bold text-gray-800">发件人显示名（可选）</label><input data-field="smtp_from_name" type="text" value={String(form.config.smtp_from_name || '')} onChange={handleConfigFieldChange} placeholder="闲鱼自动回复系统" className="w-full ios-input px-4 py-3 rounded-xl text-sm" /></div><div className="space-y-2"><label className="block text-sm font-bold text-gray-800">发件邮箱地址 <span className="text-red-500">*</span></label><input data-field="smtp_from_address" type="email" value={String(form.config.smtp_from_address || '')} onChange={handleConfigFieldChange} placeholder="your-email@qq.com" className="w-full ios-input px-4 py-3 rounded-xl text-sm" /></div></div>
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2"><label className="flex items-center gap-3 rounded-xl border border-gray-200 p-3 text-xs font-bold text-gray-700"><input type="checkbox" checked={form.config.smtp_use_tls !== false} onChange={handleChannelTlsChange} />STARTTLS（常用于 587）</label><label className="flex items-center gap-3 rounded-xl border border-gray-200 p-3 text-xs font-bold text-gray-700"><input type="checkbox" checked={form.config.smtp_use_ssl === true} onChange={handleChannelSslChange} />SSL/TLS 直连（常用于 465）</label></div>
                </div>
              )}
            </div>
          )}
          <fieldset disabled={formLocked} className="m-0 min-w-0 space-y-5 border-0 p-0">
            <NotificationEventSelector selectedEvents={form.event_types} onToggleEvent={handleToggleEvent} />
            <label className="flex items-center gap-3 cursor-pointer"><button type="button" onClick={handleToggleEnabled} className={`relative w-11 h-6 rounded-full transition-colors ${form.enabled ? 'bg-brand' : 'bg-gray-300'}`}><span className={`absolute top-0.5 left-0.5 w-5 h-5 bg-on-accent rounded-full transition-transform ${form.enabled ? 'translate-x-5' : ''}`} /></button><span className="text-sm font-bold text-gray-800">启用此渠道</span></label>
            <div className="space-y-2" data-testid="channel-account-binding">
              <label className="block text-sm font-bold text-gray-800">绑定账号</label>
              <p className="text-xs text-gray-500">只有绑定的账号产生的通知才会发送到此渠道；此处修改会同步到「账号管理 → 编辑账号」中的通知渠道绑定。</p>
              {accountsStatus === 'loading' && <div className="flex items-center gap-2 text-sm text-gray-500"><Loader2 className="w-4 h-4 animate-spin" />正在加载账号</div>}
              {accountsStatus === 'error' && <div className="flex items-center justify-between gap-2 rounded-xl bg-red-50 px-3 py-2 text-sm text-red-700"><span>账号加载失败，保存时不会改动绑定。</span><button type="button" className="font-bold whitespace-nowrap" onClick={handleRetryAccounts}>重试</button></div>}
              {accountsStatus === 'ready' && accountOptions.length === 0 && <p className="text-sm text-gray-500">暂无账号，请先在账号管理中添加账号。</p>}
              {accountsStatus === 'ready' && accountOptions.length > 0 && (
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  {accountOptions.map(
                    // option 是当前可勾选的账号。
                    option => <label key={option.id} className="flex items-center gap-2 rounded-xl border border-gray-200 px-3 py-2 text-sm font-bold text-gray-700"><input type="checkbox" data-account={option.id} checked={form.account_ids.includes(option.id)} onChange={handleToggleAccount} /><span className="truncate">{option.label}</span></label>,
                  )}
                </div>
              )}
            </div>
          </fieldset>
        </div>
        {!scanMode && <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-gray-100 px-4 py-3 sm:gap-3 sm:px-6 sm:py-4">{error && <p role="alert" className="mr-auto min-w-0 basis-full text-sm font-bold text-red-600 [overflow-wrap:anywhere] sm:basis-0 sm:grow">{error}</p>}<button type="button" onClick={onClose} className="shrink-0 rounded-xl bg-gray-100 px-5 py-2.5 font-bold text-gray-700 transition-colors hover:bg-gray-200">取消</button><button type="button" onClick={onSave} disabled={saving} className="ios-btn-primary flex shrink-0 items-center gap-2 rounded-xl px-6 py-2.5 font-bold disabled:opacity-50">{saving ? <Loader2 className="w-4 h-4 animate-spin" /> : <Check className="w-4 h-4" />}{saving ? '保存中...' : '保存'}</button></div>}
        {scanMode && <div className="px-6 py-4 border-t border-gray-100 flex items-center justify-end"><button onClick={onClose} className="px-5 py-2.5 rounded-xl bg-gray-100 hover:bg-gray-200 font-bold text-gray-700 transition-colors">取消</button></div>}
      </div>
    </div>,
    document.body,
  );
};

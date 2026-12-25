import { ClipboardList,Copy,Edit,Package,Plus,Save,Search,SlidersHorizontal,Trash2,Upload,X } from 'lucide-react';
import React from 'react';
import { createPortal } from 'react-dom';
import { Card, testCardAPI } from '../api';
import { APIRequestBuilder } from '../components/APIRequestBuilder';
import { RefundAPIEditor } from '../components/RefundAPIEditor';
import { costApplies } from '../createCardDraft';
import { apiConfigFromEditForm, updateAPIEditForm, updateRefundEditForm } from '../editConfig';
import { emptyRefundDraft } from '../refundDraft';
import { useCardActions } from '../cardActions';
import { BatchCardImportModal } from '../components/BatchCardImportModal';
import { CardBulkBar } from '../components/CardBulkBar';
import { CardCreateDialog } from '../components/CardCreateDialog';
import { CardIcon } from '../components/CardIcon';
import { CardStockDialog } from '../components/CardStockDialog';
import { DriveAssistantBanner } from '../components/DriveAssistantBanner';
import { DriveAssistantGuide } from '../../../../shared/driveAssistant/DriveAssistantGuide';
import { useCardBulkActions } from '../cardBulkActions';
import { driveAssistantIconURL } from '../../../../shared/driveAssistant/links';
import { useDriveAssistant } from '../driveAssistant';
import { useCardBatchActions,useCardsData } from '../hooks';
import { SelectAllCheckbox } from '../../../../shared/selection/SelectAllCheckbox';
import { ImageSourceField } from '../../../../shared/ui/ImageSourceField';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import type { CardListProps } from '../types';

// CardList 渲染卡密列表组件。
const CardList: React.FC<CardListProps> = ({ libraryImageChooser }) => {
  // { 解构得到当前 Hook 返回的状态和操作函数。
  const { cards, loadCards } = useCardsData();
  // cardActions 集中管理卡密编辑、新增、删除、筛选和模板动作。
  const cardActions = useCardActions({ cards, loadCards });
  // actionState 解构得到卡密页面动作协调器状态和方法。
  const {
    dataCards,
    filteredCards,
    typeFilter,
    setTypeFilter,
    nameSearch,
    setNameSearch,
    showEditModal,
    closeEdit,
    editLoading,
    editError,
    showAddModal,
    setShowAddModal,
    selectedCard,
    editForm,
    setEditForm,
    handleEdit,
    handleSaveEdit,
    handleDelete,
    toggleCardStatus,
    copyCardID,
    downloadCardTemplate,
  } = cardActions;
  // batchState 批量发布状态。
  const batchState = useCardBatchActions({ dataCards, loadCards });
  // bulk 管理卡密组多选与批量启停、删除。
  const bulk = useCardBulkActions({ cards, filteredCards, loadCards });
  // drive 管理网盘助手横幅收起状态与教程弹窗。
  const drive = useDriveAssistant();
  // stockCardId 是正在查看库存记录的卡密组标识；为空表示弹窗关闭。只存标识，补录后库存刷新能直接反映到弹窗。
  const [stockCardId, setStockCardId] = React.useState<number | null>(null);
  // stockCard 是从最新列表派生的卡密组；卡密组已被删除时弹窗随之关闭。
  const stockCard = cards.find(/* card 是列表中的一个卡密组。 */ card => card.id === stockCardId);

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      <PageHeader title="卡密库存" description="管理自动发货的卡密、链接或图片资源。">
        <div className="flex flex-wrap items-center gap-2 sm:gap-3">
          {drive.dismissed && (
            <button type="button" onClick={/* 横幅收起后从小入口打开教程。 */ () => drive.setGuideOpen(true)}
              className="px-4 py-3 bg-gray-100 hover:bg-gray-200 rounded-2xl font-bold text-gray-700 flex items-center gap-2 transition-colors">
              <img src={driveAssistantIconURL} alt="" className="h-5 w-5" />
              网盘链接导入
            </button>
          )}
          <button
            onClick={batchState.openBatchModal}
            className="px-4 py-3 bg-gray-100 hover:bg-gray-200 rounded-2xl font-bold text-gray-700 flex items-center gap-2 transition-colors"
          >
            <Upload className="w-5 h-5" />
            批量导入
          </button>
          <button
            onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowAddModal(true)}
            className="ios-btn-primary flex items-center gap-2 px-6 py-3 rounded-2xl font-bold shadow-lg shadow-blue-200 transition-transform hover:scale-105 active:scale-95"
        >
          <Plus className="w-5 h-5" />
          添加新卡密
        </button>
        </div>
      </PageHeader>

      {!drive.dismissed && <DriveAssistantBanner onOpenGuide={/* 打开教程弹窗。 */ () => drive.setGuideOpen(true)} onDismiss={drive.dismiss} />}

      <div className="ios-card rounded-xl overflow-hidden shadow-lg border-0 bg-white">
        <div className="flex flex-col gap-3 border-b border-gray-50 bg-surface-muted p-4 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex flex-1 flex-col gap-3 sm:flex-row">
            <div className="relative sm:w-48">
              <SlidersHorizontal className="pointer-events-none absolute left-4 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <select
                aria-label="按卡密类型筛选"
                value={typeFilter}
                onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setTypeFilter(event.target.value as Card['type'] | '')}
                className="ios-input w-full rounded-xl border-none bg-white py-2.5 pl-10 pr-9 text-sm shadow-sm"
              >
                <option value="">全部类型</option>
                <option value="data">批量卡密</option>
                <option value="text">文本</option>
                <option value="api">API</option>
                <option value="image">图片</option>
              </select>
            </div>
            <div className="relative w-full sm:max-w-sm">
              <Search className="pointer-events-none absolute left-4 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input
                type="search"
                aria-label="按卡密名称搜索"
                placeholder="搜索卡密名称..."
                value={nameSearch}
                onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setNameSearch(event.target.value)}
                className="ios-input w-full rounded-xl border-none bg-white py-2.5 pl-10 pr-4 text-sm shadow-sm"
              />
            </div>
          </div>
          <div className="flex items-center justify-between gap-4 whitespace-nowrap px-1">
            <SelectAllCheckbox label="全选当前结果" state={bulk.allState} disabled={bulk.busy || filteredCards.length === 0} onToggle={bulk.toggleAll} />
            <span className="text-xs font-bold text-gray-400">显示 {filteredCards.length} / {cards.length} 组</span>
          </div>
        </div>
        <CardBulkBar bulk={bulk} />
        <div className="lg:overflow-x-auto">
          <table aria-label="卡密组" role="table" className="block w-full text-left lg:table lg:min-w-[52rem] lg:table-fixed lg:border-collapse">
            <thead className="hidden lg:table-header-group">
              <tr className="bg-white text-gray-400 text-xs font-bold uppercase tracking-wider border-b border-gray-50">
                <th className="w-[23%] px-5 py-5">卡密名称</th>
                <th className="w-[8%] px-3 py-5">卡密组ID</th>
                <th className="w-[7%] px-2 py-5">类型</th>
                <th className="w-[27%] px-5 py-5">内容/库存</th>
                <th className="w-[19%] px-5 py-5">描述</th>
                <th className="w-[7%] px-2 py-5">状态</th>
                <th className="w-[9%] px-3 py-5 text-right">操作</th>
              </tr>
            </thead>
            <tbody role="rowgroup" className="block space-y-3 p-3 lg:table-row-group lg:divide-y lg:divide-gray-50 lg:space-y-0 lg:p-0">
              {filteredCards.map(/* 当前回调处理集合中的单个元素。 */ (card) => {
                // 计算库存或内容预览
                let stockInfo = '';
                if (card.type === 'data' && (card.data_content || card.sold_count)) {
                  // lines 文本行列表。
                  const lines = (card.data_content ?? '').split('\n').filter(/* 当前回调处理集合中的单个元素。 */ line => line.trim());
                  stockInfo = `未售 ${lines.length} 条 · 已售 ${card.sold_count ?? 0} 条`;
                  if (card.unit_cost && card.unit_cost !== '0.00') stockInfo += ` · 成本 ¥${card.unit_cost}`;
                } else if (card.type === 'text' && card.text_content) {
                  stockInfo = card.text_content;
                } else if (card.type === 'api' && card.api_config) {
                  stockInfo = card.api_config.url;
                } else if (card.type === 'image' && card.library_image_id) {
                  stockInfo = '图片库图片';
                } else if (card.type === 'image' && card.image_url) {
                  stockInfo = '图片链接';
                }

                return (
                  <tr key={card.id} role="row" className="group grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-3 rounded-xl border border-line p-3 transition-colors lg:table-row lg:border-0 lg:p-0 lg:hover:bg-warning-50/50">
                    <td className="col-span-2 min-w-0 align-middle lg:px-5 lg:py-5">
                      <div className="flex items-center gap-2.5">
                        <input type="checkbox" aria-label={`选择卡密 ${card.name}`} className="h-4 w-4 shrink-0" checked={bulk.selectedIds.includes(card.id)} disabled={bulk.busy} onChange={/* 切换该卡密组的选择。 */ () => bulk.toggle(card.id)} />
                        <div className="shrink-0 rounded-xl bg-gray-50 p-2 transition-colors group-hover:bg-white">
                          <CardIcon type={card.type} />
                        </div>
                        <span className="min-w-0 text-sm font-bold leading-5 text-gray-900 [overflow-wrap:anywhere] lg:line-clamp-3 lg:text-[13px]" title={card.name}>{card.name}</span>
                      </div>
                    </td>
                    <td className="min-w-0 lg:px-3 lg:py-5">
                      <button
                        onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => copyCardID(card.id)}
                        className="inline-flex max-w-full items-center gap-1 rounded-lg bg-gray-100 px-2 py-1.5 font-mono text-[11px] font-extrabold text-gray-700 transition-colors hover:bg-gray-200"
                        title="复制卡密组ID，用于批量铺货表格"
                      >
                        <span className="truncate"><span className="mr-1 font-sans lg:hidden">卡密组 ID</span>{card.id}</span>
                        <Copy className="h-3 w-3 shrink-0" />
                      </button>
                    </td>
                    <td className="lg:px-2 lg:py-5">
                      <span className={`inline-flex rounded-md px-2 py-1 text-[11px] font-bold ${
                        card.type === 'text' ? 'bg-blue-50 text-blue-600' :
                        card.type === 'data' ? 'bg-purple-50 text-purple-600' :
                        card.type === 'api' ? 'bg-blue-50 text-blue-600' :
                        'bg-pink-50 text-pink-600'
                      }`}>
                        {card.type === 'text' ? '文本' :
                         card.type === 'data' ? '批量' :
                         card.type === 'api' ? 'API' : '图片'}
                      </span>
                    </td>
                    <td className={`col-span-2 min-w-0 lg:table-cell lg:px-5 lg:py-5 ${stockInfo ? '' : 'hidden'}`}>
                      {stockInfo && <span className="mb-1 block text-xs text-gray-500 lg:hidden">内容 / 库存</span>}
                      <span className="line-clamp-3 break-all font-mono text-sm leading-5 text-gray-600" title={stockInfo}>
                        {stockInfo}
                      </span>
                    </td>
                    <td className={`col-span-2 min-w-0 lg:table-cell lg:px-5 lg:py-5 ${card.description ? '' : 'hidden'}`}>
                      <span
                        className="block break-all text-sm text-gray-500 lg:truncate"
                        title={card.description || '-'}
                      >
                        {card.description || '-'}
                      </span>
                    </td>
                    <td className="flex items-center gap-2 lg:table-cell lg:px-2 lg:py-5">
                      <span className="text-xs text-gray-500 lg:hidden">{card.enabled ? '已启用' : '已停用'}</span>
                      <button
                        onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => toggleCardStatus(card)}
                        aria-label={`切换卡密 ${card.name} 状态`}
                        aria-pressed={card.enabled}
                        className={`w-12 h-8 rounded-full relative transition-colors ${
                          card.enabled ? 'bg-green-500' : 'bg-gray-300'
                        }`}
                      >
                        <div className={`absolute top-1 w-6 h-6 bg-on-accent rounded-full shadow-sm transition-transform ${
                          card.enabled ? 'left-5' : 'left-1'
                        }`}></div>
                      </button>
                    </td>
                    <td className="lg:px-3 lg:py-5">
                      <div className="flex items-center justify-end gap-0.5">
                        {(card.type === 'data' || card.type === 'api') && (
                          <button
                            onClick={/* 打开该卡密组的库存记录弹窗。 */ () => setStockCardId(card.id)}
                            aria-label={`查看卡密 ${card.name} 库存记录`}
                            className="rounded-lg p-2.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-ink lg:p-1.5"
                            title="库存记录"
                          >
                            <ClipboardList className="w-4 h-4" />
                          </button>
                        )}
                        <button
                          onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => handleEdit(card)}
                          className="rounded-lg p-2.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-ink lg:p-1.5"
                          title="编辑"
                        >
                          <Edit className="w-4 h-4" />
                        </button>
                        <button
                          onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => handleDelete(card.id)}
                          aria-label={`删除卡密 ${card.name}`}
                          className="rounded-lg p-2.5 text-gray-500 transition-colors hover:bg-red-50 hover:text-red-500 lg:p-1.5"
                        >
                          <Trash2 className="h-4 w-4" />
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>

        {filteredCards.length === 0 && (
          <div className="py-20 text-center text-gray-400">
            <Package className="w-12 h-12 mx-auto mb-4 opacity-30" />
            <p>{cards.length === 0 ? '暂无卡密配置，请点击右上角添加。' : '没有符合当前筛选条件的卡密组。'}</p>
          </div>
        )}
      </div>

      {drive.guideOpen && <DriveAssistantGuide onClose={/* 关闭教程弹窗。 */ () => drive.setGuideOpen(false)} />}

      {/* 库存记录弹窗：按卡密组 key 挂载，切换卡密组会重置筛选并取消旧请求 */}
      {stockCard && <CardStockDialog key={stockCard.id} card={stockCard} onChanged={/* 补录或修正成功后刷新库存与已售数量。 */ () => void loadCards()} onClose={/* 关闭弹窗并丢弃卡密明文。 */ () => setStockCardId(null)} />}

      {/* 编辑卡密弹窗 - 使用 Portal */}
      {showEditModal && selectedCard && createPortal(
        <div className="modal-overlay-centered">
          <div className="modal-container">
            <div className="modal-header">
              <h3 className="text-2xl font-extrabold text-gray-900">编辑卡密</h3>
              <button
                onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => closeEdit()}
                className="p-2 rounded-xl hover:bg-gray-100 transition-colors"
              >
                <X className="w-5 h-5 text-gray-500" />
              </button>
            </div>

            <div className="modal-body">
              {editLoading && <p role="status" className="mb-4 text-gray-500">加载中…</p>}
              {editError && <div role="alert" className="mb-4 text-red-600">{editError} <button type="button" onClick={/* retryEditor 重新读取当前卡密的完整配置。 */ () => void handleEdit(selectedCard)}>重试</button></div>}
              <fieldset disabled={editLoading || !!editError} className="space-y-5">
                {/* 基本信息 */}
                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                  <div>
                    <label className="block text-sm font-bold text-gray-700 mb-2">卡密名称 <span className="text-red-500">*</span></label>
                    <input
                      type="text"
                      value={editForm.name || ''}
                      onChange={/* 当前回调处理用户交互或异步状态变化。 */ (e) => setEditForm({ ...editForm, name: e.target.value })}
                      className="w-full ios-input px-4 py-3 rounded-xl"
                      placeholder="例如：游戏点卡、会员卡等"
                    />
                  </div>
                  <div>
                    <label className="block text-sm font-bold text-gray-700 mb-2">卡券类型</label>
                    <select
                      value={editForm.type || 'text'}
                      onChange={/* 当前回调处理用户交互或异步状态变化。 */ (e) => setEditForm({ ...editForm, type: e.target.value as any })}
                      className="w-full ios-input px-4 py-3 rounded-xl"
                    >
                      <option value="">请选择类型</option>
                      <option value="data">批量库存</option>
                      <option value="text">固定文字</option>
                      <option value="image">图片</option>
                      <option value="api">API 接口</option>
                    </select>
                  </div>
                </div>

                {/* API 配置 */}
                {editForm.type === 'api' && (
                  <>
                    <APIRequestBuilder
                      key={selectedCard.id}
                      url={editForm.api_url || ''}
                      method={editForm.api_method || 'GET'}
                      timeout={editForm.api_timeout || 10}
                      headers={editForm.api_headers || ''}
                      params={editForm.api_params || ''}
                      contentType={editForm.api_content_type || 'application/json'}
                      body={editForm.api_body || ''}
                      responsePath={editForm.api_response_path || ''}
                      retryEnabled={editForm.api_retry_enabled || false}
                      onTest={/* editAPITest 合并同一保存草稿并绑定当前卡密与取消信号。 */ signal => testCardAPI(apiConfigFromEditForm(editForm), selectedCard.id, { signal })}
                      onChange={/* updateRequestField 将字段修改写回当前草稿。 */ (field, value) => setEditForm(/* updateDraft 合并最新表单与字段变更。 */ current => updateAPIEditForm(current, field, value))}
                    />
                    <RefundAPIEditor key={`refund-${selectedCard.id}-${editLoading ? 'loading' : 'ready'}`} value={editForm.api_refund || emptyRefundDraft()} onChange={/* refund 是修改后的退款草稿。 */ refund => setEditForm(/* current 是最新编辑草稿。 */ current => updateRefundEditForm(current, refund))} />
                  </>
                )}

                {/* 固定文字配置 */}
                {editForm.type === 'text' && (
                  <div className="border border-gray-200 rounded-xl p-4 bg-gray-50">
                    <h3 className="font-bold text-gray-900 mb-3">固定文字配置</h3>
                    <div>
                      <label className="block text-sm font-bold text-gray-700 mb-2">文字内容</label>
                      <textarea
                        value={editForm.text_content || ''}
                        onChange={/* 当前回调处理用户交互或异步状态变化。 */ (e) => setEditForm({ ...editForm, text_content: e.target.value })}
                        className="w-full ios-input px-4 py-3 rounded-xl h-32 resize-none"
                        placeholder="请输入要发送的固定文字内容..."
                      />
                    </div>
                  </div>
                )}

                {/* 批量数据配置 */}
                {editForm.type === 'data' && (
                  <div className="border border-gray-200 rounded-xl p-4 bg-gray-50">
                    <h3 className="font-bold text-gray-900 mb-3">批量数据配置</h3>
                    <div>
                      <label className="block text-sm font-bold text-gray-700 mb-2">数据内容（一行一个）</label>
                      <textarea
                        value={editForm.data_content || ''}
                        onChange={/* 当前回调处理用户交互或异步状态变化。 */ (e) => setEditForm({ ...editForm, data_content: e.target.value })}
                        className="w-full ios-input px-4 py-3 rounded-xl h-80 resize-none font-mono text-sm"
                        placeholder="请输入数据，每行一个：&#10;卡号1:密码1&#10;卡号2:密码2&#10;或者&#10;兑换码1&#10;兑换码2"
                      />
                      <p className="text-xs text-gray-500 mt-2">支持格式：卡号:密码 或 单独的兑换码</p>
                      <p className="text-xs text-gray-500">当前库存：<span className="font-bold text-blue-600">
                        {editForm.data_content ? editForm.data_content.split('\n').filter(/* 当前回调处理集合中的单个元素。 */ line => line.trim()).length : 0}
                      </span> 条</p>
                    </div>
                  </div>
                )}

                {/* 图片配置 */}
                {editForm.type === 'image' && (
                  <div className="border border-gray-200 rounded-xl p-4 bg-gray-50">
                    <h3 className="font-bold text-gray-900 mb-3">图片配置</h3>
                    <div>
                      <label className="block text-sm font-bold text-gray-700 mb-2">卡密图片</label>
                      <ImageSourceField
                        value={{ url: editForm.image_url || '', libraryImageId: editForm.library_image_id || 0 }}
                        onChange={/* source 是用户选择的新图片来源；外链与图片库图片互斥。 */ source => setEditForm({ ...editForm, image_url: source.url, library_image_id: source.libraryImageId })}
                        chooser={libraryImageChooser}
                        urlPlaceholder="https://example.com/image.png"
                      />
                      <p className="text-xs text-gray-500 mt-2">图片库图片发货时由服务端读取；外链图片发货时会临时下载并上传到闲鱼</p>
                    </div>
                  </div>
                )}

                {/* 成本单价：只对 data 与 API 卡密显示 */}
                {costApplies(editForm.type) && (
                  <div>
                    <label htmlFor="card-edit-unit-cost" className="block text-sm font-bold text-gray-700 mb-2">成本单价（元，可选）</label>
                    <input id="card-edit-unit-cost" inputMode="decimal" value={editForm.unit_cost ?? ''} placeholder="例如 1.50"
                      onChange={/* 修改成本单价草稿。 */ (e) => setEditForm({ ...editForm, unit_cost: e.target.value })}
                      className="w-full ios-input px-4 py-3 rounded-xl" />
                    <p className="text-xs text-gray-500 mt-2">清空表示 0；修改后只影响之后发出的卡密，已发出的按当时成本计算。</p>
                  </div>
                )}

                {/* 延时发货时间 */}
                <div>
                  <label className="block text-sm font-bold text-gray-700 mb-2">延时发货时间（秒）</label>
                  <div className="flex items-center gap-2">
                    <input
                      type="number"
                      value={editForm.delay_seconds || 0}
                      onChange={/* 当前回调处理用户交互或异步状态变化。 */ (e) => setEditForm({ ...editForm, delay_seconds: parseInt(e.target.value) || 0 })}
                      className="flex-1 ios-input px-4 py-3 rounded-xl"
                      min="0"
                      max="3600"
                      placeholder="0"
                    />
                    <span className="text-sm text-gray-500 whitespace-nowrap">秒</span>
                  </div>
                  <p className="text-xs text-gray-500 mt-1">0表示立即发货，最大3600秒（1小时）</p>
                </div>

                {/* 备注信息 */}
                <div>
                  <label className="block text-sm font-bold text-gray-700 mb-2">备注信息</label>
                  <textarea
                    value={editForm.description || ''}
                    onChange={/* 当前回调处理用户交互或异步状态变化。 */ (e) => setEditForm({ ...editForm, description: e.target.value })}
                    className="w-full ios-input px-4 py-3 rounded-xl h-40 resize-none"
                    placeholder="可选的备注信息"
                  />
                </div>

                {/* 启用状态 */}
                <div className="flex items-center justify-between p-4 bg-gray-50 rounded-xl">
                  <span className="font-bold text-gray-900">启用状态</span>
                  <button
                    type="button"
                    onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setEditForm({ ...editForm, enabled: !editForm.enabled })}
                    className={`w-14 h-8 rounded-full transition-colors duration-300 relative ${
                      editForm.enabled ? 'bg-brand' : 'bg-gray-300'
                    }`}
                  >
                    <span
                      className={`absolute top-1 w-6 h-6 bg-on-accent rounded-full shadow-md transition-transform duration-300 block ${
                        editForm.enabled ? 'translate-x-7' : 'translate-x-1'
                      }`}
                    />
                  </button>
                </div>
              </fieldset>
            </div>

            <div className="modal-footer">
              <div className="flex gap-3 w-full">
                <button
                  onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => closeEdit()}
                  className="flex-1 px-6 py-3 rounded-xl font-bold bg-gray-100 text-gray-700 hover:bg-gray-200 transition-colors"
                >
                  取消
                </button>
                <button
                  onClick={handleSaveEdit}
                  disabled={editLoading || !!editError}
                  className="flex-1 ios-btn-primary px-6 py-3 rounded-xl font-bold flex items-center justify-center gap-2"
                >
                  <Save className="w-4 h-4" />
                  保存更改
                </button>
              </div>
            </div>
          </div>
        </div>,
        document.body
      )}

      {/* 新增卡密弹窗由 cards feature 组件负责草稿与请求；创建成功后刷新库存并关闭。 */}
      {showAddModal && (
        <CardCreateDialog
          libraryImageChooser={libraryImageChooser}
          onClose={/* 关闭新增弹窗。 */ () => setShowAddModal(false)}
          onCreated={/* 创建成功后关闭弹窗并刷新库存列表。 */ () => { setShowAddModal(false); void loadCards(); }}
        />
      )}

      {/* 批量导入弹窗由 cards feature 组件负责渲染和请求边界。 */}
      <BatchCardImportModal
        dataCards={dataCards}
        downloadCardTemplate={downloadCardTemplate}
        {...batchState}
      />


    </div>
  );
};

export default CardList;

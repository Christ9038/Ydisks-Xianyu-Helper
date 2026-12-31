import { PackageCheck,RefreshCw,Truck,X } from 'lucide-react';
import React from 'react';
import { createPortal } from 'react-dom';
import type { OrderShipSummary } from '../../../../shared/ui/orderShip';
import type { OrderShipMode,OrderShipResult } from '../orderShip';

/** OrderShipDialogProps 描述发货方式弹窗的展示状态与动作。 */
export interface OrderShipDialogProps {
  /** loading 表示发货请求仍在执行，此时禁止再次提交。 */
  loading: boolean;
  /** result 是最近一次发货结果，尚未提交时为空。 */
  result: OrderShipResult | null;
  /** summary 是可选的订单核对信息；订单列表已有上下文，可以不传。 */
  summary?: OrderShipSummary;
  /** onShip 按用户选择的方式提交发货。 */
  onShip: (mode: OrderShipMode) => void;
  /** onClose 关闭弹窗，不取消已提交的发货。 */
  onClose: () => void;
}

/** OrderShipDialog 让用户选择仅修改平台状态或完整发货，并展示结果。 */
export const OrderShipDialog: React.FC<OrderShipDialogProps> = ({ loading, result, summary, onShip, onClose }) => createPortal(
  <div className="modal-overlay-centered">
    <div className="modal-container" style={{ maxWidth: '480px' }}>
      <div className="modal-header">
        <div className="flex items-center justify-between w-full">
          <h3 className="text-2xl font-extrabold text-gray-900">立即发货</h3>
          <button
            onClick={onClose}
            className="p-2 bg-gray-100 rounded-full hover:bg-gray-200 transition-colors"
          >
            <X className="w-5 h-5 text-gray-600" />
          </button>
        </div>
      </div>

      <div className="modal-body space-y-4">
        {summary && (
          <dl aria-label="待发货订单" className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 rounded-xl border border-gray-200 bg-gray-50 p-3 text-xs">
            <dt className="text-gray-500">订单号</dt><dd className="break-all font-bold text-gray-900">{summary.orderID}</dd>
            <dt className="text-gray-500">商品</dt><dd className="break-words font-bold text-gray-900">{summary.itemTitle}</dd>
            <dt className="text-gray-500">规格</dt><dd className="break-words text-gray-800">{summary.spec}</dd>
            <dt className="text-gray-500">份数 / 实付</dt><dd className="text-gray-800">{summary.quantity} / {summary.amount}</dd>
          </dl>
        )}
        <p className="text-sm text-gray-600">请选择发货方式：</p>

        {/* 选项A: 仅修改发货状态 */}
        <button
          onClick={/* 只在闲鱼标记已发货，不发送卡券。 */ () => onShip('status_only')}
          disabled={loading}
          className="w-full text-left p-4 rounded-xl border-2 border-gray-200 hover:border-gray-400 hover:bg-gray-50 transition-all disabled:opacity-50 disabled:cursor-not-allowed"
        >
          <div className="flex items-start gap-3">
            <div className="w-10 h-10 rounded-xl bg-blue-100 flex items-center justify-center flex-shrink-0 mt-0.5">
              <Truck className="w-5 h-5 text-blue-600" />
            </div>
            <div>
              <div className="font-bold text-gray-900 text-sm">仅修改闲鱼发货状态</div>
              <div className="text-xs text-gray-500 mt-1 leading-relaxed">
                不实际扣除或发送卡券，仅在闲鱼平台将订单标记为"已发货"。
                适用于已经给客户发过货、只是忘记在闲鱼修改状态的情况。
              </div>
            </div>
          </div>
        </button>

        {/* 选项B: 完整发货流程 */}
        <button
          onClick={/* 匹配规则并向买家发送卡券。 */ () => onShip('full_delivery')}
          disabled={loading}
          className="w-full text-left p-4 rounded-xl border-2 border-gray-200 hover:border-brand hover:bg-blue-50 transition-all disabled:opacity-50 disabled:cursor-not-allowed"
        >
          <div className="flex items-start gap-3">
            <div className="w-10 h-10 rounded-xl bg-blue-100 flex items-center justify-center flex-shrink-0 mt-0.5">
              <PackageCheck className="w-5 h-5 text-blue-700" />
            </div>
            <div>
              <div className="font-bold text-gray-900 text-sm">完整发货（匹配卡券并发送）</div>
              <div className="text-xs text-gray-500 mt-1 leading-relaxed">
                自动匹配发货规则、获取卡券、发送卡券信息给买家，并修改发货状态。
                适用于订单既没有发送卡券给买家、也没有修改发货状态的情况。
              </div>
            </div>
          </div>
        </button>

        {/* 加载状态 */}
        {loading && (
          <div className="flex items-center justify-center gap-2 py-3">
            <RefreshCw className="w-4 h-4 animate-spin text-gray-500" />
            <span className="text-sm text-gray-500">正在处理中...</span>
          </div>
        )}

        {/* 结果显示 */}
        {result && (
          <div className={`p-3 rounded-xl text-sm ${result.success ? 'bg-green-50 text-green-800' : 'bg-red-50 text-red-800'}`}>
            {result.success ? '✓ ' : '✗ '}{result.message}
          </div>
        )}
      </div>

      <div className="modal-footer">
        <button
          onClick={onClose}
          className="w-full px-6 py-3 rounded-xl bg-gray-100 hover:bg-gray-200 text-gray-800 font-bold transition-colors"
        >
          {result?.success ? '完成' : '取消'}
        </button>
      </div>
    </div>
  </div>,
  document.body
);

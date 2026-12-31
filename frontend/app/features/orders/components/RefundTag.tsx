import React from 'react';

/** RefundTagProps 是退款标注的展示参数。 */
export interface RefundTagProps {
  /** 平台是否标注交易成功后有退款。 */
  hasRefund?: boolean;
  /** 已退金额（元）；缺省表示平台未给出金额。 */
  amount?: string;
}

/** RefundTag 在订单状态下方标注已退款；没有退款时不渲染，金额未知时只提示有退款。 */
export const RefundTag: React.FC<RefundTagProps> = ({ hasRefund, amount }) => {
  if (!hasRefund) return null;
  return (
    <div className="mt-2">
      <span className="inline-block whitespace-nowrap rounded-lg bg-red-50 px-2 py-1 text-xs font-bold text-red-600">
        {amount ? `已退款 ¥${amount}` : '有退款'}
      </span>
    </div>
  );
};

// BuyerDailyOnceToggleProps 描述同一买家每日限一次开关的状态和变更回调。
export interface BuyerDailyOnceToggleProps {
  // enabled 表示当前规则是否开启每日限制。
  enabled: boolean;
  // gift 为 true 表示评价赠品规则，否则是求评价规则，两者超限后的处理不同。
  gift: boolean;
  // onChange 在用户切换开关时回传新状态。
  onChange: (enabled: boolean) => void;
}

// BuyerDailyOnceToggle 展示“同一买家每天只发一次”开关及超限后的处理说明。
const BuyerDailyOnceToggle = ({ enabled, gift, onChange }: BuyerDailyOnceToggleProps) => (
  <label className="block rounded-2xl border border-gray-100 bg-white p-4 text-sm font-bold text-gray-700">
    <input
      type="checkbox"
      checked={enabled}
      onChange={
        // event 是开关变更事件，只把布尔结果交给规则编辑器。
        event => onChange(event.target.checked)
      }
      className="mr-2"
    />
    同一买家每天只发一次（北京时间）
    <span className="mt-2 block text-xs font-normal text-gray-500">
      {gift
        ? '同一买家当天其他订单评价时不再发赠品，之后也不补发；订单详情里的人工补发不受限制。'
        : '同一买家当天其他到期订单顺延到次日再求评价，超出回溯窗口的不再发送。'}
    </span>
  </label>
);

export default BuyerDailyOnceToggle;

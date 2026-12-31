// ConfirmAfterDeliveryToggleProps 描述“交付后再确认发货”开关的状态、账号条件和变更回调。
export interface ConfirmAfterDeliveryToggleProps {
  // enabled 表示当前付款规则发送内容后先不确认发货。
  enabled: boolean;
  // accountConsignOff 表示已确知规则所属账号没有开启自动确认发货，此时交付后也不会确认。
  accountConsignOff: boolean;
  // onChange 在用户切换开关时回传新状态。
  onChange: (enabled: boolean) => void;
}

// ConfirmAfterDeliveryToggle 展示付款规则的“由 Agent 或 API 交付后再确认发货”开关及生效条件。
const ConfirmAfterDeliveryToggle = ({ enabled, accountConsignOff, onChange }: ConfirmAfterDeliveryToggleProps) => (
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
    由 Agent 或 API 交付后再确认发货
    <span className="mt-2 block text-xs font-normal text-gray-500">
      适合付款后先发引导文字、再由外部 Agent 生成内容的商品。勾选后，本规则发送内容后不确认发货，等 Agent 回复或 API 请求确认；一直没有收到确认时，需要手动发货。
    </span>
    {enabled && accountConsignOff ? (
      <span className="mt-2 block text-xs font-normal text-amber-700">
        该账号未开启“自动确认发货”，交付后也不会确认发货。请先在账号管理中开启。
      </span>
    ) : null}
  </label>
);

export default ConfirmAfterDeliveryToggle;

// @vitest-environment jsdom
import { act,cleanup,fireEvent,render,screen } from '@testing-library/react';
import { afterEach,beforeEach,expect,test,vi } from 'vitest';
import type { OrderShipTarget } from '../../../../shared/ui/orderShip';
import type { OrderBatchResponse } from '../api';
import { manualShipOrder } from '../api';
import OrderShipHost from './OrderShipHost';

vi.mock('../api', /* 只替换会触发平台动作的发货接口。 */ () => ({ manualShipOrder: vi.fn() }));

/** makeTarget 构造一次打开请求。 */
const makeTarget = (requestId: number, orderID: string): OrderShipTarget => ({ requestId, orderID, itemTitle: `商品-${orderID}`, spec: '版本：月卡', quantity: '2 份', amount: '¥9.90' });

beforeEach(/* 重置发货接口替身。 */ () => { vi.resetAllMocks(); });
afterEach(/* 移除弹窗。 */ () => cleanup());

test('按请求打开并显示订单摘要，关闭后同一订单可再次打开', /* 验证摘要与 requestId 语义。 */ () => {
  // onClosed 记录关闭通知。
  const onClosed = vi.fn();
  // view 是发货宿主渲染结果。
  const view = render(<OrderShipHost target={makeTarget(1, 'a')} onChanged={vi.fn()} onClosed={onClosed} />);
  // summary 是弹窗中的订单核对信息。
  const summary = screen.getByLabelText('待发货订单');
  for (const /* text 是摘要必须包含的字段。 */ text of ['a', '商品-a', '版本：月卡', '2 份 / ¥9.90']) expect(summary.textContent).toContain(text);
  fireEvent.click(screen.getByRole('button', { name: '取消' }));
  expect(onClosed).toHaveBeenCalledTimes(1);
  expect(screen.queryByText('请选择发货方式：')).toBeNull();
  view.rerender(<OrderShipHost target={makeTarget(2, 'a')} onChanged={vi.fn()} onClosed={onClosed} />);
  expect(screen.getByText('请选择发货方式：')).toBeTruthy();
});

test('发货未结束时关闭再打开仍不能重复提交，成功后通知刷新', /* 验证宿主持续挂载时的重复提交保护。 */ async () => {
  // resolveShip 放行在途发货。
  let resolveShip!: (value: OrderBatchResponse) => void;
  vi.mocked(manualShipOrder).mockImplementationOnce(/* 发货由测试收束。 */ () => new Promise(/* resolve 是发货完成函数。 */ resolve => { resolveShip = resolve; }));
  // onChanged 记录订单刷新通知。
  const onChanged = vi.fn();
  // view 是发货宿主渲染结果。
  const view = render(<OrderShipHost target={makeTarget(1, 'a')} onChanged={onChanged} onClosed={vi.fn()} />);
  fireEvent.click(screen.getByText('完整发货（匹配卡券并发送）'));
  fireEvent.click(screen.getByRole('button', { name: '取消' }));
  view.rerender(<OrderShipHost target={makeTarget(2, 'a')} onChanged={onChanged} onClosed={vi.fn()} />);
  // submit 是重新打开后的完整发货按钮。
  const submit = screen.getByText('完整发货（匹配卡券并发送）').closest('button')!;
  expect(submit.disabled).toBe(true);
  fireEvent.click(submit);
  expect(manualShipOrder).toHaveBeenCalledTimes(1);
  await act(/* 放行首次发货。 */ async () => { resolveShip({ results: [{ order_id: 'a', success: true, message: '完成' }] } as OrderBatchResponse); });
  expect(onChanged).toHaveBeenCalledTimes(1);
  expect(submit.disabled).toBe(false);
});

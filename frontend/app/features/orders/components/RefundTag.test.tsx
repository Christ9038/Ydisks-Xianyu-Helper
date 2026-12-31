// @vitest-environment jsdom
import { cleanup,render } from '@testing-library/react';
import { afterEach,describe,expect,test } from 'vitest';
import { RefundTag } from './RefundTag';

describe('RefundTag', /* 验证订单退款标注的三种显示。 */ () => {
  afterEach(/* 卸载渲染树。 */ () => cleanup());

  test('有金额时显示已退金额，金额未知时只提示有退款，没有退款时不显示', /* 依次渲染三种退款事实。 */ () => {
    expect(render(<RefundTag hasRefund amount="35.50" />).container.textContent).toBe('已退款 ¥35.50');
    expect(render(<RefundTag hasRefund />).container.textContent).toBe('有退款');
    expect(render(<RefundTag amount="35.50" />).container.textContent).toBe('');
  });
});

// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen } from '@testing-library/react';
import { afterEach,describe,expect,test,vi } from 'vitest';
import ConfirmAfterDeliveryToggle from './ConfirmAfterDeliveryToggle';

afterEach(/* 当前回调清理开关测试 DOM。 */ () => cleanup());

describe('ConfirmAfterDeliveryToggle', /* 当前回调验证交付后确认发货开关。 */ () => {
  test('回传新选择，仅在开启且账号未开自动确认发货时提示', /* 当前回调验证受控状态与提示条件。 */ () => {
    // onChange 是记录用户选择的回调替身；hint 是账号未开启自动确认发货的提示文字。
    const onChange = vi.fn();
    // hint 匹配账号条件提示。
    const hint = /该账号未开启“自动确认发货”/;
    // view 是可切换属性的渲染结果。
    const view = render(<ConfirmAfterDeliveryToggle enabled={false} accountConsignOff onChange={onChange} />);
    expect(screen.queryByText(hint)).toBeNull();
    fireEvent.click(screen.getByRole('checkbox'));
    expect(onChange).toHaveBeenCalledWith(true);
    view.rerender(<ConfirmAfterDeliveryToggle enabled accountConsignOff onChange={onChange} />);
    expect(screen.getByText(hint)).toBeTruthy();
    view.rerender(<ConfirmAfterDeliveryToggle enabled accountConsignOff={false} onChange={onChange} />);
    expect(screen.queryByText(hint)).toBeNull();
  });
});

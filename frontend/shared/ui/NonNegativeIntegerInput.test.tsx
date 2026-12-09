// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import React, { useState } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import NonNegativeIntegerInput from './NonNegativeIntegerInput';
import { parseNonNegativeInteger } from './nonNegativeInteger';

// Harness 持有已提交值，模拟父组件把提交结果写回配置后再传回输入框。
const Harness: React.FC<{ /** initial 是初始提交值。 */ initial: number; /** onCommit 记录每次提交。 */ onCommit: (value: number) => void }> = ({ initial, onCommit }) => {
  // value、setValue 是父组件持有的已提交值。
  const [value, setValue] = useState(initial);
  return <NonNegativeIntegerInput ariaLabel="等待小时" value={value} onCommit={/* 当前回调写回并记录提交值。 */ next => { setValue(next); onCommit(next); }} />;
};

describe('parseNonNegativeInteger', /* 当前测试组验证非负整数解析。 */ () => {
  test('只接受非负整数文本', /* 当前回调覆盖合法与中间态输入。 */ () => {
    expect(parseNonNegativeInteger('0')).toBe(0);
    expect(parseNonNegativeInteger(' 24 ')).toBe(24);
    expect(parseNonNegativeInteger('')).toBeNull();
    expect(parseNonNegativeInteger('0.')).toBeNull();
    expect(parseNonNegativeInteger('0.5')).toBeNull();
    expect(parseNonNegativeInteger('-1')).toBeNull();
    expect(parseNonNegativeInteger('1e3')).toBeNull();
    expect(parseNonNegativeInteger('99999999999999999999')).toBeNull();
  });
});

describe('NonNegativeIntegerInput', /* 当前测试组验证输入框的编辑行为。 */ () => {
  afterEach(/* 每个用例后卸载渲染内容。 */ cleanup);

  test('清空旧值后输入新值不会被默认值打断', /* 当前回调模拟删除 24 后输入 4。 */ () => {
    // onCommit 记录提交值。
    const onCommit = vi.fn();
    render(<Harness initial={24} onCommit={onCommit} />);
    // input 是被测输入框。
    const input = screen.getByLabelText('等待小时') as HTMLInputElement;
    fireEvent.change(input, { target: { value: '' } });
    expect(input.value).toBe('');
    expect(onCommit).not.toHaveBeenCalled();
    fireEvent.change(input, { target: { value: '4' } });
    expect(input.value).toBe('4');
    expect(onCommit).toHaveBeenLastCalledWith(4);
  });

  test('允许输入 0，非法中间态不提交且失焦后恢复最后一次提交的值', /* 当前回调覆盖 0、小数与失焦。 */ () => {
    // onCommit 记录提交值。
    const onCommit = vi.fn();
    render(<Harness initial={72} onCommit={onCommit} />);
    // input 是被测输入框。
    const input = screen.getByLabelText('等待小时') as HTMLInputElement;
    fireEvent.change(input, { target: { value: '0' } });
    expect(onCommit).toHaveBeenLastCalledWith(0);
    fireEvent.change(input, { target: { value: '0.5' } });
    expect(onCommit).toHaveBeenCalledTimes(1);
    fireEvent.blur(input);
    expect(input.value).toBe('0');
    fireEvent.change(input, { target: { value: '' } });
    fireEvent.blur(input);
    expect(input.value).toBe('0');
  });
});

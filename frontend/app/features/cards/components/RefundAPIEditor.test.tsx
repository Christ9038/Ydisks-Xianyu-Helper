// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { emptyRefundDraft } from '../refundDraft';
import { RefundAPIEditor } from './RefundAPIEditor';

afterEach(/* 每个用例结束后卸载组件。 */ () => cleanup());

describe('RefundAPIEditor', /* 验证退款模板默认收起并遮挡已有内容。 */ () => {
  test('模板区默认收起，已有请求头、参数和正文默认遮挡，点显示后才明文展示', /* 验证遮挡行为。 */ () => {
    // onChange 是草稿变化回调替身。
    const onChange = vi.fn();
    // value 是已填写模板的退款草稿。
    const value = { ...emptyRefundDraft(), enabled: true, url: 'https://example.com/refund', headers: '{"Authorization":"Bearer secret"}', params: '{"sign":"abc"}', body: '{"token":"xyz"}' };
    render(<RefundAPIEditor value={value} onChange={onChange} />);
    expect(screen.queryByLabelText('退款请求头 JSON')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /请求头、参数与正文模板/ }));
    expect(screen.queryByLabelText('退款请求头 JSON')).toBeNull();
    expect(screen.queryByLabelText('退款查询参数 JSON')).toBeNull();
    expect(screen.queryByLabelText('退款正文 JSON')).toBeNull();
    expect(screen.queryByText(/Bearer secret/)).toBeNull();
    // revealButtons 是三个模板的显示按钮。
    const revealButtons = screen.getAllByRole('button', { name: '显示' });
    expect(revealButtons).toHaveLength(3);
    fireEvent.click(revealButtons[0]);
    expect((screen.getByLabelText('退款请求头 JSON') as HTMLTextAreaElement).value).toBe('{"Authorization":"Bearer secret"}');
  });

  test('空模板直接显示输入框，输入后保持明文', /* 验证空模板的输入流程。 */ () => {
    // onChange 是草稿变化回调替身。
    const onChange = vi.fn();
    render(<RefundAPIEditor value={{ ...emptyRefundDraft(), method: 'POST' }} onChange={onChange} />);
    fireEvent.click(screen.getByRole('button', { name: /请求头、参数与正文模板/ }));
    fireEvent.change(screen.getByLabelText('退款请求头 JSON'), { target: { value: '{"X":"1"}' } });
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ headers: '{"X":"1"}' }));
  });
});

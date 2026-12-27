// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { AccountOption, SecurityViolationList } from '../api';

// securityMocks 保存安全中心页面测试使用的 API 替身。
const securityMocks = vi.hoisted(/* securityMockFactory 创建页面测试共享替身。 */ () => ({
  accounts: [
    { id: 'account-1', nickname: 'Alpha' },
    { id: 'account-2', nickname: 'Beta' },
  ] as AccountOption[],
  fetchAccounts: vi.fn(),
  fetchSecurityViolations: vi.fn(),
  fetchSecurityViolationDetail: vi.fn(),
}));

vi.mock('../api', /* securityApiMockFactory 提供账号、违规列表与详情读取替身。 */ () => ({
  fetchAccounts: securityMocks.fetchAccounts,
  fetchSecurityViolations: securityMocks.fetchSecurityViolations,
  fetchSecurityViolationDetail: securityMocks.fetchSecurityViolationDetail,
  isAccountBlockedError: /* error 是待判断的查询错误。 */ (error: { /* code 是服务端错误码。 */ code?: string }) => error.code === 'platform_risk_verification',
  VIOLATION_STATUS_TABS: [
    { value: '', label: '全部' },
    { value: '10', label: '待处罚' },
    { value: '0', label: '处罚中' },
  ],
}));

import SecurityCenter from './SecurityCenter';

/** emptyViolations 构造一条空违规列表响应。 */
const emptyViolations = (score: number | null): SecurityViolationList => ({
  success: true,
  score,
  data: [],
  total: 0,
  page: 1,
  page_size: 20,
  has_next: false,
});

/** sampleViolation 是页面测试使用的一条违规记录。 */
const sampleViolation: SecurityViolationList['data'][number] = {
  punish_id: '1206345041129',
  title: '其它-假冒品牌',
  reason: '商品信息违规',
  impact: '扣分',
  point: 2,
  punish_time: 1735100000000,
  status: 0,
  status_text: '处罚中',
};

describe('SecurityCenter', () => {
  beforeEach(/* 重置 API 替身默认行为。 */ () => {
    securityMocks.fetchAccounts.mockResolvedValue(securityMocks.accounts);
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(100));
  });
  afterEach(/* 清理渲染与替身。 */ () => {
    cleanup();
    vi.clearAllMocks();
  });

  test('闲气值读取失败时展示“读取失败”而不是 0 分', /* 断言读取失败文案且不显示 0 分。 */ async () => {
    // score 为 null 表示平台闲气值读取失败。
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(null));
    render(<SecurityCenter />);
    await waitFor(/* 等待违规查询完成。 */ () => {
      expect(screen.getByText('闲气值读取失败')).toBeTruthy();
    });
    expect(screen.queryByText('0')).toBeNull();
  });

  test('切换账号后新结果返回前清空上一账号结果', /* 断言切换账号后旧结果被清空。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(95));
    render(<SecurityCenter />);
    // 等待首个账号加载完成，出现闲气值。
    await waitFor(/* 等待闲气值卡片渲染。 */ () => {
      expect(screen.getByText('95')).toBeTruthy();
    });
    // 切换账号：新查询挂起，上一账号结果应被清空。
    securityMocks.fetchSecurityViolations.mockReturnValue(new Promise(/* 挂起新查询保持加载态，观察旧结果是否被清空。 */ () => {}));
    fireEvent.change(screen.getByLabelText('账号'), { target: { value: 'account-2' } });
    await waitFor(/* 等待旧结果被清空。 */ () => {
      expect(screen.queryByText('95')).toBeNull();
    });
  });

  test('切换账号时忽略被取消的旧请求', /* 断言旧请求的取消错误和过期结果都不影响新结果。 */ async () => {
    // rejectOld 用于在新请求完成后让旧请求按共享请求层的真实行为失败。
    let rejectOld: (reason: Error) => void = () => {};
    securityMocks.fetchSecurityViolations.mockReturnValueOnce(new Promise(/* reject 是旧请求的失败回调。 */ (_resolve, reject) => { rejectOld = reject; }));
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(88));
    render(<SecurityCenter />);
    await waitFor(/* 等待首个账号的请求发出。 */ () => expect(securityMocks.fetchSecurityViolations).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('账号'), { target: { value: 'account-2' } });
    await screen.findByText('88');
    await act(/* 触发旧请求的取消错误。 */ async () => rejectOld(new Error('请求已取消')));
    expect(screen.queryByText('请求已取消')).toBeNull();
    expect(screen.getByText('88')).toBeTruthy();
  });

  test('切换账号后忽略迟到的旧结果', /* 断言旧账号的过期响应不覆盖新账号。 */ async () => {
    // resolveOld 用于在新请求完成后返回旧账号结果。
    let resolveOld: (value: SecurityViolationList) => void = () => {};
    securityMocks.fetchSecurityViolations.mockReturnValueOnce(new Promise(/* resolve 是旧请求的成功回调。 */ resolve => { resolveOld = resolve; }));
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(88));
    render(<SecurityCenter />);
    await waitFor(/* 等待首个账号的请求发出。 */ () => expect(securityMocks.fetchSecurityViolations).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('账号'), { target: { value: 'account-2' } });
    await screen.findByText('88');
    await act(/* 返回旧账号的过期结果。 */ async () => resolveOld(emptyViolations(11)));
    expect(screen.queryByText('11')).toBeNull();
    expect(screen.getByText('88')).toBeTruthy();
  });

  test('翻页失败时清空旧结果并可重试', /* 断言失败后不保留上一页内容，重试沿用当前页码。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValueOnce({ ...emptyViolations(95), has_next: true });
    securityMocks.fetchSecurityViolations.mockRejectedValueOnce(new Error('安全中心平台请求失败'));
    securityMocks.fetchSecurityViolations.mockResolvedValue({ ...emptyViolations(77), page: 2 });
    render(<SecurityCenter />);
    await screen.findByText('95');
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    await screen.findByText('安全中心平台请求失败');
    expect(screen.queryByText('95')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '重试' }));
    await screen.findByText('77');
    expect(screen.queryByText('安全中心平台请求失败')).toBeNull();
    expect(securityMocks.fetchSecurityViolations.mock.lastCall?.[0]).toMatchObject({ page: 2 });
  });

  test('账号列表加载失败时提示错误', /* 断言账号读取失败不发起违规查询。 */ async () => {
    securityMocks.fetchAccounts.mockRejectedValue(new Error('network'));
    render(<SecurityCenter />);
    await screen.findByText('账号列表加载失败');
    expect(securityMocks.fetchSecurityViolations).not.toHaveBeenCalled();
  });

  test('账号被风控时提示处理方式且不提供重试', /* 断言停止类错误不引导用户继续请求。 */ async () => {
    securityMocks.fetchSecurityViolations.mockRejectedValue(Object.assign(new Error('闲鱼要求安全验证'), { code: 'platform_risk_verification' }));
    render(<SecurityCenter />);
    await screen.findByText(/闲鱼要求安全验证.*已暂停/);
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull();
  });

  test('违规商品默认不请求详情，点击查看商品后才展示名称与 ID', /* 断言按需读取不自动扇出且字段正确展示。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValue({ ...emptyViolations(96), data: [sampleViolation], total: 1 });
    securityMocks.fetchSecurityViolationDetail.mockResolvedValue({ punish_id: '1206345041129', item_id: '1108876813178', item_title: '其它-猫将军《测试商品》' });
    render(<SecurityCenter />);
    await screen.findAllByText('其它-假冒品牌');
    expect(securityMocks.fetchSecurityViolationDetail).not.toHaveBeenCalled();
    fireEvent.click(screen.getAllByRole('button', { name: '查看商品' })[0]);
    await screen.findAllByText('其它-猫将军《测试商品》');
    expect(screen.getAllByText('1108876813178').length).toBeGreaterThan(0);
    expect(securityMocks.fetchSecurityViolationDetail).toHaveBeenCalledTimes(1);
    expect(securityMocks.fetchSecurityViolationDetail).toHaveBeenCalledWith(
      { cookie_id: 'account-1', punish_id: 1206345041129 },
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    );
  });

  test('无关联商品时展示无关联商品占位', /* 断言空商品字段走占位文案。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValue({ ...emptyViolations(96), data: [sampleViolation], total: 1 });
    securityMocks.fetchSecurityViolationDetail.mockResolvedValue({ punish_id: '1206345041129', item_id: '', item_title: '' });
    render(<SecurityCenter />);
    await screen.findAllByText('其它-假冒品牌');
    fireEvent.click(screen.getAllByRole('button', { name: '查看商品' })[0]);
    expect((await screen.findAllByText('无关联商品')).length).toBeGreaterThan(0);
  });

  test('查看商品失败后普通错误可重试', /* 断言详情读取失败展示错误且重试成功。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValue({ ...emptyViolations(96), data: [sampleViolation], total: 1 });
    securityMocks.fetchSecurityViolationDetail.mockRejectedValueOnce(new Error('违规商品查询失败'));
    securityMocks.fetchSecurityViolationDetail.mockResolvedValue({ punish_id: '1206345041129', item_id: '1108876813178', item_title: '其它-猫将军《测试商品》' });
    render(<SecurityCenter />);
    await screen.findAllByText('其它-假冒品牌');
    fireEvent.click(screen.getAllByRole('button', { name: '查看商品' })[0]);
    await screen.findAllByText('违规商品查询失败');
    fireEvent.click(screen.getAllByRole('button', { name: '重试' })[0]);
    await screen.findAllByText('其它-猫将军《测试商品》');
    expect(securityMocks.fetchSecurityViolationDetail).toHaveBeenCalledTimes(2);
  });

  test('查看商品遇到账号阻断时不提供重试', /* 断言详情阻断类错误同样不引导用户重试。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValue({ ...emptyViolations(96), data: [sampleViolation], total: 1 });
    securityMocks.fetchSecurityViolationDetail.mockRejectedValue(Object.assign(new Error('平台暂停'), { code: 'platform_risk_verification' }));
    render(<SecurityCenter />);
    await screen.findAllByText('其它-假冒品牌');
    fireEvent.click(screen.getAllByRole('button', { name: '查看商品' })[0]);
    await screen.findAllByText(/平台暂停.*已暂停/);
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull();
  });

  test('一条违规商品读取完成前禁用其他行的查看按钮', /* 断言不会连续发起多条详情请求，完成后恢复可用。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValue({ ...emptyViolations(96), data: [sampleViolation, { ...sampleViolation, punish_id: '1206345041130' }], total: 2 });
    // finish 完成首条详情请求。
    let finish: (detail: { /** punish_id 是违规编号。 */ punish_id: string; /** item_id 是商品 ID。 */ item_id: string; /** item_title 是商品名称。 */ item_title: string }) => void = /* 占位实现，由 Promise 替换。 */ () => undefined;
    securityMocks.fetchSecurityViolationDetail.mockReturnValue(new Promise(/* resolve 是首条请求的完成函数。 */ (resolve) => { finish = resolve; }));
    render(<SecurityCenter />);
    await screen.findAllByText('其它-假冒品牌');
    fireEvent.click(screen.getAllByRole('button', { name: '查看商品' })[0]);
    // others 是另一条违规的桌面与手机按钮。
    const others = await screen.findAllByRole('button', { name: '查看商品' });
    expect(others.length).toBeGreaterThan(0);
    others.forEach(/* button 是另一条违规的查看按钮。 */ (button) => {
      expect((button as HTMLButtonElement).disabled).toBe(true);
      fireEvent.click(button);
    });
    expect(securityMocks.fetchSecurityViolationDetail).toHaveBeenCalledTimes(1);
    finish({ punish_id: '1206345041129', item_id: '1108876813178', item_title: '测试商品' });
    await screen.findAllByText('测试商品');
    screen.getAllByRole('button', { name: '查看商品' }).forEach(/* button 是恢复可用的查看按钮。 */ (button) => expect((button as HTMLButtonElement).disabled).toBe(false));
  });

  test('翻页加载期间禁用旧列表的查看按钮', /* 断言不为即将消失的行请求平台。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValueOnce({ ...emptyViolations(96), data: [sampleViolation], total: 40, has_next: true });
    securityMocks.fetchSecurityViolations.mockReturnValue(new Promise(/* 第二页始终未返回。 */ () => undefined));
    render(<SecurityCenter />);
    await screen.findAllByText('其它-假冒品牌');
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    await waitFor(/* 等待旧行按钮被禁用。 */ () => {
      screen.getAllByRole('button', { name: '查看商品' }).forEach(/* button 是旧列表的查看按钮。 */ (button) => expect((button as HTMLButtonElement).disabled).toBe(true));
    });
    fireEvent.click(screen.getAllByRole('button', { name: '查看商品' })[0]);
    expect(securityMocks.fetchSecurityViolationDetail).not.toHaveBeenCalled();
  });

  test('切换账号后清空已加载的违规商品详情', /* 断言详情缓存不会跨账号残留。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValueOnce({ ...emptyViolations(96), data: [sampleViolation], total: 1 });
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(88));
    securityMocks.fetchSecurityViolationDetail.mockResolvedValue({ punish_id: '1206345041129', item_id: '1108876813178', item_title: '其它-猫将军《测试商品》' });
    render(<SecurityCenter />);
    await screen.findAllByText('其它-假冒品牌');
    fireEvent.click(screen.getAllByRole('button', { name: '查看商品' })[0]);
    await screen.findAllByText('其它-猫将军《测试商品》');
    fireEvent.change(screen.getByLabelText('账号'), { target: { value: 'account-2' } });
    await screen.findByText('88');
    await waitFor(/* 等待旧账号商品详情被清空。 */ () => {
      expect(screen.queryByText('其它-猫将军《测试商品》')).toBeNull();
    });
  });
});

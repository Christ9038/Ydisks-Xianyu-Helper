import { describe, expect, test } from 'vitest';
import { ApiError } from '../../../shared/http/client';
import { isAccountBlockedError } from './api';

describe('isAccountBlockedError', /* 账号阻断错误识别用例集合。 */ () => {
  test.each([
    ['platform_risk_verification', true],
    ['platform_session_expired', true],
    ['platform_query_paused', true],
    ['http_502', false],
  ])('%s 是否属于账号阻断：%s', /* code、expected 是错误码与期望判断结果。 */ (code, expected) => {
    expect(isAccountBlockedError(new ApiError(502, { code, message: '失败', request_id: 'r1' }))).toBe(expected);
  });

  test('普通错误不属于账号阻断', /* 断言非接口错误仍可重试。 */ () => {
    expect(isAccountBlockedError(new Error('请求超时'))).toBe(false);
  });
});

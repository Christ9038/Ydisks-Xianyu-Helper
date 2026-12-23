import type { CardAPIRefundEditor, CardAPIRefundInput } from './models';

/** 退款 API 编辑草稿；模板以 JSON 文本编辑，只在当前弹窗内存在。 */
export interface RefundDraft {
  /** 是否在买家发起退款时回调。 */ enabled: boolean;
  /** 退款判断接口地址。 */ url: string;
  /** 请求方法。 */ method: 'GET' | 'POST';
  /** 超时秒数。 */ timeout: number;
  /** 请求头 JSON 文本。 */ headers: string;
  /** 查询参数 JSON 文本。 */ params: string;
  /** 正文 JSON 文本。 */ body: string;
  /** 正文编码类型。 */ contentType: string;
}

/** 返回空白的退款草稿：默认关闭、POST、10 秒、JSON 正文。 */
export const emptyRefundDraft = (): RefundDraft => ({ enabled: false, url: '', method: 'POST', timeout: 10, headers: '', params: '', body: '', contentType: 'application/json' });

/** 把服务端编辑视图转换为草稿；未配置时返回空白草稿。 */
export const refundDraftFromEditor = (refund?: CardAPIRefundEditor): RefundDraft => {
  if (!refund) return emptyRefundDraft();
  // emptyJSON 判断模板文本是否只是空对象，空对象在编辑框里显示为空白。
  const emptyJSON = (value: string): string => (value.replace(/\s/g, '') === '{}' ? '' : value);
  return {
    enabled: refund.enabled, url: refund.url, method: refund.method === 'GET' ? 'GET' : 'POST', timeout: refund.timeout_seconds || 10,
    headers: emptyJSON(refund.headers), params: emptyJSON(refund.params), body: emptyJSON(refund.body), contentType: refund.content_type || 'application/json',
  };
};

/** 把草稿转换为提交配置：关闭且没有地址时返回 null 以清除退款配置，否则整体替换。 */
export const refundInputFromDraft = (draft: RefundDraft): CardAPIRefundInput | null => {
  if (!draft.enabled && !draft.url.trim()) return null;
  return {
    enabled: draft.enabled, url: draft.url.trim(), method: draft.method, timeout_seconds: draft.timeout || 10,
    headers: draft.headers.trim() || {}, params: draft.params.trim() || {}, body: draft.body.trim() || {}, content_type: draft.contentType || 'application/json',
  };
};

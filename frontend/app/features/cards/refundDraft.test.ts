import { expect, test } from 'vitest';
import { apiConfigFromAddForm, apiConfigFromEditForm, updateRefundEditForm } from './editConfig';
import { emptyAddForm } from './createCardDraft';
import { emptyRefundDraft, refundDraftFromEditor, refundInputFromDraft } from './refundDraft';

test('编辑视图转换为草稿，空对象模板显示为空白', /* 验证回显转换。 */ () => {
  expect(refundDraftFromEditor(undefined)).toEqual(emptyRefundDraft());
  expect(refundDraftFromEditor({ enabled: true, url: 'https://e.com/r', method: 'GET', timeout_seconds: 0, content_type: '', headers: '{"K":"v"}', params: '{}', body: '{ }' }))
    .toEqual({ enabled: true, url: 'https://e.com/r', method: 'GET', timeout: 10, headers: '{"K":"v"}', params: '', body: '', contentType: 'application/json' });
});

test('关闭且无地址时清除退款配置，否则整体提交', /* 验证提交转换。 */ () => {
  expect(refundInputFromDraft(emptyRefundDraft())).toBeNull();
  expect(refundInputFromDraft({ ...emptyRefundDraft(), enabled: true, url: ' https://e.com/r ', headers: '{"K":"v"}' }))
    .toEqual({ enabled: true, url: 'https://e.com/r', method: 'POST', timeout_seconds: 10, headers: '{"K":"v"}', params: {}, body: {}, content_type: 'application/json' });
});

test('编辑时未改动退款草稿则省略 refund，改动后整体提交；新建总是提交', /* 验证保留语义。 */ () => {
  // untouched 是只回显、未修改退款的编辑草稿。
  const untouched = apiConfigFromEditForm({ api_refund: { ...emptyRefundDraft(), enabled: true, url: 'https://e.com/r' }, api_refund_dirty: false });
  expect(untouched.refund).toBeUndefined();
  // changed 是修改退款后的编辑草稿。
  const changed = updateRefundEditForm({ name: '卡' }, { ...emptyRefundDraft(), enabled: true, url: 'https://e.com/r2' });
  expect(changed.api_refund_dirty).toBe(true);
  expect(apiConfigFromEditForm(changed).refund).toMatchObject({ url: 'https://e.com/r2', enabled: true });
  expect(apiConfigFromEditForm(updateRefundEditForm({}, emptyRefundDraft())).refund).toBeNull();
  expect(apiConfigFromAddForm({ ...emptyAddForm(), type: 'api', content: 'https://e.com/card' }).refund).toBeNull();
});

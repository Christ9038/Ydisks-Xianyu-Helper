// parseNonNegativeInteger 把输入框文本 text 解析为非负整数；空白、负数、小数、科学计数或非数字返回 null，
// 调用方据此判断“尚未输入完成”而不是把中间态（如清空后、"0."）当作有效值写入配置。
export const parseNonNegativeInteger = (text: string): number | null => {
  // trimmed 是去除首尾空白后的输入文本。
  const trimmed = text.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  // value 是解析出的十进制整数。
  const value = Number(trimmed);
  return Number.isSafeInteger(value) ? value : null;
};

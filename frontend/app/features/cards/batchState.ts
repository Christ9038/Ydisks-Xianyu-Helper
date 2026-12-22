import type { Card } from './api';

// filterCards 按类型和名称筛选卡密组，两个条件同时满足才保留。
export const filterCards = (
  cards: Card[],
  typeFilter: Card['type'] | '',
  nameSearch: string,
): Card[] => {
  // keyword 是去除首尾空格并转为小写的名称搜索词。
  const keyword = nameSearch.trim().toLocaleLowerCase();
  return cards.filter(
    // card 是待判断是否符合筛选条件的卡密组。
    card => (
    (!typeFilter || card.type === typeFilter)
    && (!keyword || card.name.toLocaleLowerCase().includes(keyword))
    ),
  );
};

// trimmedAppendLines 将追加文本拆成去除首尾空白后的非空行，保留原始顺序和重复行。
const trimmedAppendLines = (content: string): string[] => content
  .split('\n')
  .map(
    // line 是追加文本中的单行原始内容。
    line => line.trim(),
  )
  .filter(Boolean);

// previewAppendContent 将追加文本转换为去除空行、按首次出现去重后的卡密预览列表，与服务端去重规则一致。
export const previewAppendContent = (content: string): string[] => Array.from(new Set(trimmedAppendLines(content)));

// countAppendDuplicates 返回追加文本中重复出现、提交时会被去掉的卡密行数。
export const countAppendDuplicates = (content: string): number => {
  // lines 是去除空行后的全部卡密行。
  const lines = trimmedAppendLines(content);
  return lines.length - new Set(lines).size;
};

// canSubmitAppend 判断当前追加表单是否具备目标卡密组和有效内容。
export const canSubmitAppend = (targetId: string, content: string, busy: boolean): boolean => Boolean(
  targetId && previewAppendContent(content).length > 0 && !busy,
);

// isCurrentCardRequest 判断卡密目标切换后响应是否仍属于当前请求。
export const isCurrentCardRequest = (
  requestGeneration: number,
  currentGeneration: number,
  requestTargetId: string,
  currentTargetId: string,
): boolean => requestGeneration === currentGeneration && requestTargetId === currentTargetId;

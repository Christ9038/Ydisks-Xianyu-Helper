import { useMemo,useState } from 'react';
import { countHidden,selectionState,toggleAllVisible,type SelectionState } from '../../../shared/selection/selection';
import { removeCardData } from './api';
import type { CardRemoveDataResult } from './models';
import { useSaleSubmission } from './saleCorrections';
import { unsoldLines } from './saleRecords';

// maxRequestBytes 是单次删除请求中卡密 JSON 的字节上限；服务端请求体上限为 1 MiB，留出余量后分批提交。
const maxRequestBytes = 512 * 1024;

// UnsoldRow 是未售库存中的一行。
export interface UnsoldRow {
  // key 由“同内容的第几次出现 + 内容”组成，库存刷新后同一卡密仍能对应，重复行也互不混淆。
  key: string;
  // content 是卡密明文，只在弹窗存续期间保留。
  content: string;
}

// unsoldRows 把库存正文转换为带稳定标识的行，顺序与发货顺序一致。
export const unsoldRows = (dataContent: string | undefined): UnsoldRow[] => {
  // seen 统计每条卡密已出现的次数。
  const seen = new Map<string, number>();
  return unsoldLines(dataContent).map(/* content 是一条未售卡密。 */ content => {
    // occurrence 是该内容此前出现的次数。
    const occurrence = seen.get(content) ?? 0;
    seen.set(content, occurrence + 1);
    return { key: `${occurrence}:${content}`, content };
  });
};

// PasteMatch 是粘贴内容与未售库存的匹配结果。
export interface PasteMatch {
  // keys 是匹配到的行标识。
  keys: string[];
  // missing 是粘贴内容中不在未售库存的条数。
  missing: number;
}

// matchPasted 逐条匹配粘贴的卡密：同一内容粘贴几次就最多匹配几行，未命中的计入 missing。
export const matchPasted = (rows: UnsoldRow[], pasted: string): PasteMatch => {
  // known 是库存全部行标识。
  const known = new Set(rows.map(/* row 取行标识。 */ row => row.key));
  // wanted 是粘贴内容按相同规则生成的行标识，因此可以直接按标识比较。
  const wanted = unsoldRows(pasted).map(/* row 取行标识。 */ row => row.key);
  // keys 是同时存在于库存的标识。
  const keys = wanted.filter(/* key 保留库存中存在的行。 */ key => known.has(key));
  return { keys, missing: wanted.length - keys.length };
};

// chunkLines 按 JSON 编码后的字节数把卡密拆成多个请求；单条超过上限时独占一批，由服务端判断。
export const chunkLines = (lines: string[], limit = maxRequestBytes): string[][] => {
  // encoder 用于计算 UTF-8 字节数。
  const encoder = new TextEncoder();
  // chunks 是已拆分的批次。
  const chunks: string[][] = [];
  // size 是最后一批的累计字节数。
  let size = 0;
  for (const /* line 是当前卡密。 */ line of lines) {
    // bytes 是该条编码后的长度，含分隔逗号。
    const bytes = encoder.encode(JSON.stringify(line)).length + 1;
    if (chunks.length === 0 || size + bytes > limit) {
      chunks.push([]);
      size = 0;
    }
    chunks[chunks.length - 1].push(line);
    size += bytes;
  }
  return chunks;
};

// UnsoldSelectionOptions 描述未售卡密多选依赖的库存与通知回调。
export interface UnsoldSelectionOptions {
  // cardId 是所属卡密组标识。
  cardId: number;
  // dataContent 是最新库存正文，刷新后选择会自动剔除已不存在的行。
  dataContent: string | undefined;
  // onBusy 在删除开始与结束时调用，供弹窗锁定其他操作。
  onBusy: (busy: boolean) => void;
  // onRemoved 在删除成功后携带结果提示调用，由弹窗展示并刷新库存。
  onRemoved: (message: string) => void;
  // onFailed 在删除失败后调用；部分批次可能已生效，需要刷新库存。
  onFailed: () => void;
}

// UnsoldSelectionState 暴露未售卡密的搜索、多选与批量删除。
export interface UnsoldSelectionState {
  // total 是未售总条数。
  total: number;
  // visibleRows 是符合搜索与“只看已选”条件的全部行，界面只渲染其中一部分。
  visibleRows: UnsoldRow[];
  // selected 是仍在库存中的已选行标识。
  selected: ReadonlySet<string>;
  // hiddenCount 是已选但不在当前结果中的数量。
  hiddenCount: number;
  // allState 是“全选当前结果”的三态，覆盖未渲染的行。
  allState: SelectionState;
  // search 是搜索文本；onlySelected 表示只看已选。
  search: string;
  onlySelected: boolean;
  // error 是最近一次删除失败的提示。
  error: string | null;
  // setSearch 更新搜索文本；setOnlySelected 切换只看已选。
  setSearch: (value: string) => void;
  setOnlySelected: (value: boolean) => void;
  // toggle 切换单行；toggleAll 切换当前全部结果；clear 清空选择。
  toggle: (key: string) => void;
  // toggleAll 切换当前全部结果。
  toggleAll: () => void;
  clear: () => void;
  // selectPasted 勾选与粘贴内容匹配的行，并返回匹配结果供界面提示。
  selectPasted: (text: string) => PasteMatch;
  // removeSelected 确认后删除已选卡密。
  removeSelected: () => Promise<void>;
}

// useUnsoldSelection 管理未售卡密多选与删除；写入期间由 onBusy 锁定弹窗，保证失败提示仍有组件可以展示。
export const useUnsoldSelection = ({ cardId, dataContent, onBusy, onRemoved, onFailed }: UnsoldSelectionOptions): UnsoldSelectionState => {
  // rows 按库存正文缓存；库存可达数万行，避免每次输入都重新拆分。
  const rows = useMemo(/* 库存变化时重新拆行。 */ () => unsoldRows(dataContent), [dataContent]);
  // picked 是勾选过的行标识，可能含已被发出的行，使用前与库存取交集。
  const [picked, setPicked] = useState<string[]>([]);
  // search 保存搜索文本。
  const [search, setSearch] = useState('');
  // onlySelected 保存是否只看已选。
  const [onlySelected, setOnlySelected] = useState(false);
  // submission 管理删除请求的进行中状态与错误。
  const submission = useSaleSubmission('删除未售卡密失败', onBusy);

  // pickedSet 用于快速判断某行是否被勾选。
  const pickedSet = new Set(picked);
  // selectedRows 是已选且仍在库存的行。
  const selectedRows = rows.filter(/* row 保留被勾选的行。 */ row => pickedSet.has(row.key));
  // selectedKeys 是已选行标识。
  const selectedKeys = selectedRows.map(/* row 取行标识。 */ row => row.key);
  // keyword 是不区分大小写的搜索词。
  const keyword = search.trim().toLocaleLowerCase();
  // onlyActive 表示“只看已选”实际生效；没有选中项时忽略，避免列表空白。
  const onlyActive = onlySelected && selectedRows.length > 0;
  // visibleRows 是当前结果的全部行。
  const visibleRows = (onlyActive ? selectedRows : rows).filter(/* row 保留内容包含搜索词的行。 */ row => !keyword || row.content.toLocaleLowerCase().includes(keyword));
  // visibleKeys 是当前结果的行标识。
  const visibleKeys = visibleRows.map(/* row 取行标识。 */ row => row.key);

  // selectPasted 在现有选择上追加匹配行，并切到“只看已选”便于核对。
  const selectPasted = (text: string): PasteMatch => {
    // match 是粘贴内容的匹配结果。
    const match = matchPasted(rows, text);
    if (match.keys.length > 0) {
      setPicked(/* current 是最新选择。 */ current => Array.from(new Set([...current, ...match.keys])));
      setSearch('');
      setOnlySelected(true);
    }
    return match;
  };

  // removeSelected 分批提交；任一批失败即停止并清空选择，要求用户按刷新后的库存重新核对。
  const removeSelected = async (): Promise<void> => {
    if (selectedRows.length === 0) return;
    if (!confirm(`确认删除选中的 ${selectedRows.length} 条未售卡密吗？删除后不可撤销，也不会记入已售记录。`)) return;
    // summary 累计各批删除结果。
    const summary: CardRemoveDataResult = { removed: 0, missing: 0 };
    // ok 表示全部批次均已成功。
    const ok = await submission.submit(/* 依次提交每一批。 */ async () => {
      for (const /* lines 是一批待删除卡密。 */ lines of chunkLines(selectedRows.map(/* row 取卡密内容。 */ row => row.content))) {
        // result 是该批的删除结果。
        const result = await removeCardData(cardId, lines);
        summary.removed += result.removed;
        summary.missing += result.missing;
      }
    });
    setPicked([]);
    setOnlySelected(false);
    if (ok) onRemoved(`已删除 ${summary.removed} 条未售卡密${summary.missing > 0 ? `；${summary.missing} 条已不在库存（可能刚被发出）` : ''}`);
    else onFailed();
  };

  return {
    total: rows.length, visibleRows, selected: new Set(selectedKeys), hiddenCount: countHidden(selectedKeys, visibleKeys),
    allState: selectionState(visibleKeys, selectedKeys), search, onlySelected: onlyActive, error: submission.error, setSearch, setOnlySelected,
    toggle: /* key 是被点击的行标识。 */ key => setPicked(/* current 是最新选择。 */ current => (current.includes(key) ? current.filter(/* item 保留其他行。 */ item => item !== key) : [...current, key])),
    toggleAll: /* 切换当前全部结果。 */ () => setPicked(/* current 是最新选择。 */ current => toggleAllVisible(current, visibleKeys)),
    clear: /* 清空选择。 */ () => { setPicked([]); setOnlySelected(false); },
    selectPasted, removeSelected,
  };
};

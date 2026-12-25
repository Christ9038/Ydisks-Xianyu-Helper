import { useEffect,useRef,useState } from 'react';
import { runSequentially,type SequentialResult } from '../../../shared/async/sequential';
import { countHidden,selectionState,toggleAllVisible,type SelectionState } from '../../../shared/selection/selection';
import type { Card } from './api';
import { deleteCard,updateCard } from './api';
import { unsoldLines } from './saleRecords';

// maxFailureDetails 限制结果提示中逐项展示的失败原因数量，避免提示过长。
const maxFailureDetails = 5;

// CardBulkNotice 是一次批量操作结束后的提示。
export interface CardBulkNotice {
  // text 是汇总文案，包含失败组的名称与原因，不含卡密内容。
  text: string;
  // tone 区分全部成功与存在失败。
  tone: 'ok' | 'warn';
}

// CardBulkOptions 描述批量操作依赖的列表数据和刷新动作。
export interface CardBulkOptions {
  // cards 是当前用户的全部卡密组。
  cards: Card[];
  // filteredCards 是当前筛选条件下可见的卡密组。
  filteredCards: Card[];
  // loadCards 在批量操作结束后刷新列表。
  loadCards: () => Promise<void>;
}

// CardBulkState 暴露卡密组多选状态与批量动作。
export interface CardBulkState {
  // selectedIds 是仍存在于列表中的已选卡密组标识。
  selectedIds: number[];
  // hiddenCount 是已选但被当前筛选隐藏的数量。
  hiddenCount: number;
  // allState 是“全选当前结果”的三态。
  allState: SelectionState;
  // busy 表示批量操作进行中，期间禁止改变选择或重复提交。
  busy: boolean;
  // notice 是最近一次批量操作的结果；null 表示不展示。
  notice: CardBulkNotice | null;
  // toggle 切换单个卡密组的选择。
  toggle: (id: number) => void;
  // toggleAll 全选或取消当前筛选结果，不影响被隐藏的已选项。
  toggleAll: () => void;
  // clear 清空全部选择。
  clear: () => void;
  // dismissNotice 关闭结果提示。
  dismissNotice: () => void;
  // removeSelected 确认后逐个删除已选卡密组。
  removeSelected: () => Promise<void>;
  // setSelectedEnabled 把已选卡密组逐个改为指定启用状态，已是该状态的跳过。
  setSelectedEnabled: (enabled: boolean) => Promise<void>;
}

// summarizeCardBulk 把批量结果转换为提示；verb 是“删除”等动作名，nameOf 返回卡密组名称。
export const summarizeCardBulk = (result: SequentialResult, verb: string, nameOf: (id: number) => string): CardBulkNotice => {
  if (result.failures.length === 0) return { text: `已${verb} ${result.succeeded.length} 组。`, tone: 'ok' };
  // detail 是逐项失败原因，超出上限的部分省略。
  const detail = result.failures.slice(0, maxFailureDetails).map(/* failure 转换为“名称：原因”。 */ failure => `${nameOf(failure.id)}：${failure.message}`).join('；');
  return { text: `已${verb} ${result.succeeded.length} 组，${result.failures.length} 组失败（${detail}${result.failures.length > maxFailureDetails ? '…' : ''}）。失败的组仍保持选中。`, tone: 'warn' };
};

// useCardBulkActions 管理卡密组多选与批量启停、删除；请求逐个执行，页面卸载后停止剩余请求。
export const useCardBulkActions = ({ cards, filteredCards, loadCards }: CardBulkOptions): CardBulkState => {
  // pickedIds 是用户勾选过的标识，可能包含刷新后已不存在的组，使用前须与列表取交集。
  const [pickedIds, setPickedIds] = useState<number[]>([]);
  // busy 表示批量请求进行中。
  const [busy, setBusy] = useState(false);
  // notice 保存最近一次结果提示。
  const [notice, setNotice] = useState<CardBulkNotice | null>(null);
  // running 保存进行中批次的取消控制器，同时拦截同一渲染周期内的重复提交。
  const running = useRef<AbortController | null>(null);
  useEffect(/* 注册卸载清理。 */ () => /* 页面卸载时停止尚未开始的剩余请求。 */ () => running.current?.abort(), []);

  // selected 是已选且仍存在的卡密组。
  const selected = cards.filter(/* card 保留被勾选的卡密组。 */ card => pickedIds.includes(card.id));
  // selectedIds 是已选卡密组标识；visibleIds 是当前筛选结果的标识。
  const selectedIds = selected.map(/* card 取标识。 */ card => card.id);
  const visibleIds = filteredCards.map(/* card 取标识。 */ card => card.id);

  // run 逐个执行 action，结束后保留失败项的选择并只刷新一次列表。
  const run = async (targets: Card[], verb: string, action: (card: Card) => Promise<unknown>): Promise<void> => {
    if (running.current) return;
    // controller 控制本批次；中止后不再写入页面状态。
    const controller = new AbortController();
    running.current = controller;
    setBusy(true);
    setNotice(null);
    // byId 用于按标识取回卡密组及其名称。
    const byId = new Map(targets.map(/* card 建立标识索引。 */ card => [card.id, card]));
    // result 是逐项执行汇总，单项失败不会抛出。
    const result = await runSequentially([...byId.keys()], /* id 是当前处理的卡密组标识。 */ id => action(byId.get(id)!),
      /* error 是单项失败原因，优先展示服务端说明。 */ error => (error instanceof Error && error.message ? error.message : `${verb}失败`), controller.signal);
    if (controller.signal.aborted) return;
    setPickedIds(result.failures.map(/* failure 取失败组标识，保持选中以便重试。 */ failure => failure.id));
    setNotice(summarizeCardBulk(result, verb, /* id 是失败组标识。 */ id => byId.get(id)?.name ?? String(id)));
    await loadCards();
    running.current = null;
    if (!controller.signal.aborted) setBusy(false);
  };

  // removeSelected 删除前说明组数和将一并丢失的未售卡密条数。
  const removeSelected = async (): Promise<void> => {
    if (selected.length === 0 || running.current) return;
    // stock 是所选 data 卡密组中尚未售出的卡密总数。
    const stock = selected.reduce(/* total 是累计条数，card 是当前卡密组。 */ (total, card) => total + (card.type === 'data' ? unsoldLines(card.data_content).length : 0), 0);
    if (!confirm(`确认删除选中的 ${selected.length} 个卡密组吗？${stock > 0 ? `其中 ${stock} 条未售卡密会一并删除。` : ''}此操作不可撤销。`)) return;
    await run(selected, '删除', /* card 是待删除的卡密组。 */ card => deleteCard(card.id));
  };

  // setSelectedEnabled 只处理状态需要改变的组；不提交库存正文，避免旧快照覆盖自动发货结果。
  const setSelectedEnabled = async (enabled: boolean): Promise<void> => {
    if (selected.length === 0 || running.current) return;
    // verb 是用户可见的动作名。
    const verb = enabled ? '启用' : '停用';
    // targets 是当前状态与目标不同的卡密组。
    const targets = selected.filter(/* card 排除已是目标状态的组。 */ card => card.enabled !== enabled);
    if (targets.length === 0) {
      setNotice({ text: `所选卡密组均已${verb}。`, tone: 'ok' });
      return;
    }
    await run(targets, verb, /* card 是待切换的卡密组。 */ card => updateCard(card.id, { ...card, enabled, data_content: undefined }));
  };

  // changeSelection 应用新的选择并清除旧结果提示，避免把上次结果误认为本次操作的反馈。
  const changeSelection = (update: (current: number[]) => number[]): void => {
    setNotice(null);
    setPickedIds(update);
  };

  return {
    selectedIds, hiddenCount: countHidden(selectedIds, visibleIds), allState: selectionState(visibleIds, selectedIds), busy, notice,
    toggle: /* 切换单个卡密组，并清除上一次操作的结果。 */ id => changeSelection(/* current 是最新选择。 */ current => (current.includes(id) ? current.filter(/* item 保留其他已选项。 */ item => item !== id) : [...current, id])),
    toggleAll: /* 切换当前筛选结果。 */ () => changeSelection(/* current 是最新选择。 */ current => toggleAllVisible(current, visibleIds)),
    clear: /* 清空选择。 */ () => setPickedIds([]),
    dismissNotice: /* 关闭提示。 */ () => setNotice(null),
    removeSelected, setSelectedEnabled,
  };
};

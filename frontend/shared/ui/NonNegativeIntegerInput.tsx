import React, { useState } from 'react';
import { parseNonNegativeInteger } from './nonNegativeInteger';

// NonNegativeIntegerInputProps 描述非负整数输入框的已提交值、提交回调与展示属性。
interface NonNegativeIntegerInputProps {
  /** value 是当前已提交（写入配置）的非负整数。 */ value: number;
  /** onCommit 在用户输入构成合法非负整数且与当前值不同时调用，参数为新值。 */ onCommit: (value: number) => void;
  /** ariaLabel 是读屏与测试使用的输入框名称。 */ ariaLabel: string;
  /** className 是输入框样式。 */ className?: string;
}

// NonNegativeIntegerInput 渲染一个非负整数输入框：编辑期间保留原始文本，只有合法整数才提交，
// 清空或中间态不会被替换成默认值（避免删除旧值再输入时变成 724 之类的错误值）；失焦后显示最后一次提交的值。
const NonNegativeIntegerInput: React.FC<NonNegativeIntegerInputProps> = ({ value, onCommit, ariaLabel, className }) => {
  // draft、setDraft 是编辑中的原始文本；null 表示未在编辑，直接显示已提交的值。
  const [draft, setDraft] = useState<string | null>(null);
  return (
    <input
      type="number"
      min={0}
      step={1}
      inputMode="numeric"
      aria-label={ariaLabel}
      className={className}
      value={draft ?? String(value)}
      onChange={/* 当前回调保存原始文本，合法整数才提交。 */ event => {
        // text 是输入框当前原始文本。
        const text = event.target.value;
        setDraft(text);
        // parsed 是原始文本解析出的非负整数，中间态为 null。
        const parsed = parseNonNegativeInteger(text);
        if (parsed !== null && parsed !== value) onCommit(parsed);
      }}
      onBlur={/* 当前回调结束编辑，显示最后一次提交的值。 */ () => setDraft(null)}
    />
  );
};

export default NonNegativeIntegerInput;

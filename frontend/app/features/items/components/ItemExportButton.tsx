import { Download } from 'lucide-react';
import React from 'react';
import { useItemExport } from '../itemExport';

// ItemExportButtonProps 描述商品导出按钮需要的筛选条件。
export interface ItemExportButtonProps {
  // cookieId 是当前列表的账号筛选；空字符串表示导出全部账号的商品。
  cookieId: string;
}

// ItemExportButton 把当前账号筛选下的商品列表导出为 CSV，失败时在按钮旁显示原因。
export const ItemExportButton: React.FC<ItemExportButtonProps> = ({ cookieId }) => {
  // state 是导出请求状态。
  const state = useItemExport();
  return (
    <div className="flex flex-col gap-1">
      <button type="button" disabled={state.exporting} onClick={/* 点击导出当前筛选的商品。 */ () => void state.runExport(cookieId)}
        className="flex items-center gap-2 rounded-2xl bg-gray-100 px-4 py-3 font-bold text-gray-700 transition-colors hover:bg-gray-200 disabled:opacity-50">
        <Download className="h-4 w-4" />
        {state.exporting ? '正在导出…' : '导出商品'}
      </button>
      {state.error && <span role="alert" className="text-xs text-red-600">{state.error}</span>}
    </div>
  );
};
